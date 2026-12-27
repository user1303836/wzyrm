package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

func (s *Server) handleChannelFolder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	id, folder, err := s.db.ChannelFolder(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	online := false
	switch r.Method {
	case http.MethodGet:
		if folder.Path != "" {
			if root, err := s.store.OpenChannelFolder(folder); err == nil {
				online = true
				root.Close()
			}
		}
	case http.MethodPut:
		var body struct {
			Path string `json:"path"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Path == "" {
			writeError(w, http.StatusBadRequest, storage.ErrInvalidFolder.Error())
			return
		}
		folder, err = s.store.BindChannelFolder(body.Path)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		online = true
	case http.MethodDelete:
		folder = storage.ChannelFolder{}
	}
	if r.Method == http.MethodPut || r.Method == http.MethodDelete {
		_, ev, err := s.db.UpdateChannel(r.Context(), id, db.UpdateChannelInput{LocalFolder: &folder}, auth.ActorID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusOK, map[string]any{"local_folder": folder.Path, "online": online})
}

type folderImportResult struct {
	Imported int  `json:"imported"`
	Skipped  int  `json:"skipped"`
	Errors   int  `json:"errors"`
	More     bool `json:"more,omitempty"`
}

func (s *Server) handleImportChannelFolder(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	id, folder, err := s.db.ChannelFolder(ctx, r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	if folder.Path == "" {
		writeError(w, http.StatusConflict, "Link a folder to this channel first.")
		return
	}
	root, err := s.store.OpenChannelFolder(folder)
	if err != nil {
		mapDBError(w, err)
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		mapDBError(w, storage.ErrFolderUnavailable)
		return
	}
	defer dir.Close()
	var result folderImportResult
	for {
		entries, err := dir.ReadDir(128)
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("read channel folder: %v", err)
			mapDBError(w, storage.ErrFolderUnavailable)
			return
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				result.More = true
				writeJSON(w, http.StatusOK, result)
				return
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") || !entry.Type().IsRegular() || !utf8.ValidString(name) {
				result.Skipped++
				continue
			}
			path := filepath.Join(folder.Path, name)
			if found, err := s.db.HasLinkedPath(ctx, id, path); err != nil {
				mapDBError(w, err)
				return
			} else if found {
				result.Skipped++
				continue
			}
			if result.Imported >= 200 {
				result.More = true
				writeJSON(w, http.StatusOK, result)
				return
			}
			hash, size, err := storage.HashFolderFile(ctx, root, name)
			if err != nil {
				log.Printf("hash channel file %q: %v", name, err)
				result.Errors++
				continue
			}
			kind, mime := storage.ClassifyAttachment(name, "")
			in := db.CreateItemInput{
				ChannelID: id, ActorID: auth.ActorID, TokenID: auth.TokenID, Scopes: auth.Scopes,
				SourceDevice: auth.sourceName("Local folder"), FolderImport: true,
				Attachments: []db.CreateAttachmentInput{{
					UploadFolder: &folder, Kind: kind, MimeType: mime, Filename: name, SizeBytes: size, BlobHash: hash,
					StorageMode: "linked", StorageBackend: "local", LinkedPath: path,
				}},
			}
			err = s.importFolderItem(ctx, in, r.Header.Get("X-Wzyrm-Client"))
			switch {
			case errors.Is(err, db.ErrAlreadyLinked):
				result.Skipped++
			case err != nil:
				mapDBError(w, err)
				return
			default:
				result.Imported++
			}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) importFolderItem(ctx context.Context, in db.CreateItemInput, clientID string) error {
	defer s.store.BeginIngest()()
	item, ev, err := s.db.CreateItem(ctx, in)
	if err != nil {
		return err
	}
	att := item.Attachments[0]
	s.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, item.CreatedAt)
	ev.ClientID = clientID
	s.bus.Publish(ev)
	s.media.Enqueue(att.ID)
	return nil
}
