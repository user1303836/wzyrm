package api

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

type exportTarget struct {
	ItemID          string `json:"item_id"`
	AttachmentID    string `json:"attachment_id,omitempty"`
	ExpectedChannel string `json:"expected_channel,omitempty"`
	ExpectedSeq     int64  `json:"expected_seq,omitempty"`
	ExpectedHash    string `json:"expected_hash,omitempty"`
	ExpectedSize    *int64 `json:"expected_size,omitempty"`
	RequireManaged  bool   `json:"require_managed,omitempty"`
}

func liveScopeFromAuth(a AuthInfo) db.LiveScope {
	return db.LiveScope{
		LocalOwner: a.LocalOwner,
		IsToken:    a.IsToken,
		TokenID:    a.TokenID,
		IsDevice:   a.IsDevice,
		DeviceID:   a.DeviceID,
		Scopes:     a.Scopes,
	}
}

func (s *Server) handleExportBundle(w http.ResponseWriter, r *http.Request) {
	if _, ok := readableChannels(w, r); !ok {
		return
	}
	var req struct {
		Title       string         `json:"title"`
		Targets     []exportTarget `json:"targets"`
		StrictOrder bool           `json:"strict_order,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || len(req.Targets) == 0 || len(req.Targets) > 2000 || len(req.Title) > 1024 {
		writeError(w, http.StatusBadRequest, "expected a title and 1 to 2000 export targets")
		return
	}
	items, orderedFiles, err := s.exportItems(r, req.Targets, req.StrictOrder)
	if err != nil {
		mapDBError(w, err)
		return
	}
	title := strings.Join(strings.Fields(req.Title), " ")
	if title == "" {
		title = "wzyrm Shelf"
	}
	date := time.Now().UTC().Format(time.DateOnly)
	folder := workspaceSlug(title) + "-" + date
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": folder + ".zip"}))
	w.Header().Set("Cache-Control", "private, no-store")
	archive := zip.NewWriter(w)
	var writeErr error
	if req.StrictOrder {
		writeErr = s.writeStrictOrderedFiles(r, archive, orderedFiles, folder)
	} else {
		writeErr = s.writeWorkspace(r, archive, items, folder, title, date)
	}
	if writeErr != nil || archive.Close() != nil {
		// Do not finalize or report success for a truncated original.
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) exportItems(r *http.Request, targets []exportTarget, strictOrder bool) ([]model.Item, []model.Attachment, error) {
	refs := make([]db.LiveRef, len(targets))
	var ids []string
	seenItem := make(map[string]bool, len(targets))
	for i, target := range targets {
		if target.ItemID == "" {
			return nil, nil, db.ErrInvalidInput
		}
		if !seenItem[target.ItemID] {
			seenItem[target.ItemID] = true
			ids = append(ids, target.ItemID)
		}
		refs[i] = db.LiveRef{
			ItemID:          target.ItemID,
			AttachmentID:    target.AttachmentID,
			ExpectedChannel: target.ExpectedChannel,
			ExpectedSeq:     target.ExpectedSeq,
			ExpectedHash:    target.ExpectedHash,
			ExpectedSize:    target.ExpectedSize,
			RequireManaged:  target.RequireManaged || strictOrder,
		}
	}
	scope := liveScopeFromAuth(authFromCtx(r.Context()))
	resolved, _, err := s.db.ResolveWorkspaceItems(r.Context(), scope, time.Now().UTC(), refs)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]model.Item, len(resolved))
	for _, item := range resolved {
		byID[item.ID] = item
	}

	if strictOrder {
		var ordered []model.Attachment
		for _, target := range targets {
			files := byID[target.ItemID].Attachments
			if id := target.AttachmentID; id != "" {
				i := slices.IndexFunc(files, func(a model.Attachment) bool { return a.ID == id })
				if i < 0 {
					return nil, nil, db.ErrNotFound
				}
				ordered = append(ordered, files[i])
			} else {
				if len(files) == 0 {
					return nil, nil, db.ErrNotFound
				}
				ordered = append(ordered, files...)
			}
		}
		return nil, ordered, nil
	}

	// Resolve every pair before opening the first stream, including targets
	// that overlap with a whole post already on the shelf.
	selected := make(map[string][]model.Attachment)
	seen := make(map[string]bool)
	for _, target := range targets {
		files := byID[target.ItemID].Attachments
		if id := target.AttachmentID; id != "" {
			i := slices.IndexFunc(files, func(a model.Attachment) bool { return a.ID == id })
			if i < 0 {
				return nil, nil, db.ErrNotFound
			}
			files = files[i : i+1]
		}
		for _, file := range files {
			if !seen[file.ID] {
				selected[target.ItemID] = append(selected[target.ItemID], file)
				seen[file.ID] = true
			}
		}
	}
	items := make([]model.Item, len(ids))
	for i, id := range ids {
		items[i] = byID[id]
		items[i].Attachments = selected[id]
	}
	return items, nil, nil
}

func workspaceSlug(title string) string {
	var slug strings.Builder
	dash := false
	for _, ch := range strings.ToLower(title) {
		if !unicode.IsLetter(ch) && !unicode.IsNumber(ch) {
			dash = slug.Len() > 0
			continue
		}
		width := utf8.RuneLen(ch)
		if dash {
			width++
		}
		if slug.Len()+width > 80 {
			break
		}
		if dash {
			slug.WriteByte('-')
			dash = false
		}
		slug.WriteRune(ch)
	}
	if slug.Len() == 0 {
		return "wzyrm-shelf"
	}
	return slug.String()
}

func workspaceFilename(raw string) string {
	base := raw[strings.LastIndexAny(raw, `/\`)+1:]
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(base))
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return "attachment"
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		name = "_" + name
	}
	if len(name) > 200 {
		ext := path.Ext(name)
		if len(ext) > 33 {
			ext = ""
		}
		end := 200 - len(ext)
		for !utf8.RuneStart(name[end]) {
			end--
		}
		head := strings.TrimRight(name[:end], ". ")
		if head == "" {
			head = "attachment"
		}
		name = head + ext
	}
	return name
}

func nextWorkspaceName(used map[string]bool, raw string) string {
	name := workspaceFilename(raw)
	ext := path.Ext(name)
	if ext == name {
		ext = ""
	}
	candidate := name
	for i := 2; used[strings.ToLower(candidate)]; i++ {
		candidate = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), i, ext)
	}
	used[strings.ToLower(candidate)] = true
	return candidate
}

var escapeLabel = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "<", "&lt;", ">", "&gt;")

func countLabel(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func writeEntry(b *strings.Builder, item model.Item) {
	title := ""
	sources := []string{}
	for _, link := range item.Links {
		if title == "" {
			title = strings.TrimSpace(link.Title)
		}
		sources = append(sources, link.URL, link.CanonicalURL)
	}
	if title == "" && len(item.Attachments) > 0 {
		title = workspaceFilename(item.Attachments[0].Filename)
	}
	if title == "" {
		title, _, _ = strings.Cut(strings.TrimSpace(item.Body), "\n")
	}
	if title == "" {
		title = "Note"
	}
	title = strings.Join(strings.Fields(title), " ")
	if runes := []rune(title); len(runes) > 100 {
		title = string(runes[:100]) + "…"
	}
	fmt.Fprintf(b, "\n## %s\n\n#%s · Saved %s", escapeLabel.Replace(title), item.ChannelSlug, item.CreatedAt.UTC().Format(time.RFC3339))
	tags := slices.Clone(item.Tags)
	for _, file := range item.Attachments {
		tags = append(tags, file.Tags...)
	}
	seen := make(map[string]bool)
	for _, tag := range tags {
		if !seen[tag.Name] {
			fmt.Fprintf(b, " · #%s", escapeLabel.Replace(tag.Name))
			seen[tag.Name] = true
		}
	}
	b.WriteString("\n")
	sourceURLs := make(map[string]bool)
	for _, raw := range append(sources, db.ExtractURLs(item.Body)...) {
		if !sourceURLs[raw] && db.IsDumpableTabURL(raw) && !strings.ContainsAny(raw, "<>\n\r") {
			fmt.Fprintf(b, "\n<%s>\n", raw)
			sourceURLs[raw] = true
		}
	}
	var note []string
	for _, line := range strings.Split(item.Body, "\n") {
		if !sourceURLs[strings.TrimSpace(line)] {
			note = append(note, line)
		}
	}
	body := strings.TrimSpace(strings.Join(note, "\n"))
	if first, rest, _ := strings.Cut(body, "\n"); strings.TrimSpace(first) == title {
		body = strings.TrimSpace(rest)
	}
	if body != "" {
		fmt.Fprintf(b, "\n%s\n", body)
	}
}

func (s *Server) writeWorkspace(r *http.Request, archive *zip.Writer, items []model.Item, folder, title, date string) error {
	var body strings.Builder
	used := make(map[string]bool)
	skipped := 0
	if _, err := archive.Create(folder + "/files/"); err != nil {
		return err
	}
	for _, item := range items {
		writeEntry(&body, item)
		for _, file := range item.Attachments {
			if err := r.Context().Err(); err != nil {
				return err
			}
			src, size, err := s.store.OpenAttachment(r.Context(), file.StorageMode, file.BlobHash, file.LinkedPath)
			if err != nil {
				skipped++
				fmt.Fprintf(&body, "\nUnavailable: %s\n", escapeLabel.Replace(workspaceFilename(file.Filename)))
				continue
			}
			name := nextWorkspaceName(used, file.Filename)
			dest, err := archive.CreateHeader(&zip.FileHeader{Name: folder + "/files/" + name, Method: zip.Store, Modified: file.CreatedAt})
			if err == nil {
				verify := file.StorageMode != "linked" && file.BlobHash != ""
				digest := sha256.New()
				if verify {
					dest = io.MultiWriter(dest, digest)
				}
				var written int64
				written, err = io.Copy(dest, src)
				if err == nil && size >= 0 && written != size {
					err = io.ErrUnexpectedEOF
				}
				if err == nil && verify && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), file.BlobHash) {
					err = fmt.Errorf("checksum mismatch exporting attachment %s", file.ID)
				}
			}
			src.Close()
			if err != nil {
				return err
			}
			body.WriteString("\n")
			if file.Kind == "image" {
				body.WriteString("!")
			}
			fmt.Fprintf(&body, "[%s](./files/%s)\n", escapeLabel.Replace(name), url.PathEscape(name))
		}
	}
	index, err := archive.Create(folder + "/INDEX.md")
	if err != nil {
		return err
	}
	summary := fmt.Sprintf("# %s\n\nExported %s · %s · %s", escapeLabel.Replace(title), date, countLabel(len(items), "item"), countLabel(len(used), "file"))
	if skipped > 0 {
		summary += fmt.Sprintf(" · %d skipped", skipped)
	}
	_, err = io.WriteString(index, summary+"\n"+body.String())
	return err
}

func (s *Server) writeStrictOrderedFiles(r *http.Request, archive *zip.Writer, files []model.Attachment, folder string) error {
	width := len(fmt.Sprintf("%d", len(files)))
	if width < 2 {
		width = 2
	}
	for idx, file := range files {
		if err := r.Context().Err(); err != nil {
			return err
		}
		if file.StorageMode == "linked" || file.BlobHash == "" {
			return fmt.Errorf("strict export requires managed original for %s", file.ID)
		}
		src, size, err := s.store.OpenAttachment(r.Context(), file.StorageMode, file.BlobHash, file.LinkedPath)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("%0*d-%s", width, idx+1, workspaceFilename(file.Filename))
		dest, err := archive.CreateHeader(&zip.FileHeader{Name: folder + "/" + name, Method: zip.Store, Modified: file.CreatedAt})
		if err == nil {
			digest := sha256.New()
			var written int64
			written, err = io.Copy(io.MultiWriter(dest, digest), src)
			if err == nil && size >= 0 && written != size {
				err = io.ErrUnexpectedEOF
			}
			if err == nil && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), file.BlobHash) {
				err = fmt.Errorf("checksum mismatch exporting attachment %s", file.ID)
			}
		}
		src.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
