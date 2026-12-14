package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func (a AuthInfo) sourceName(name string) string {
	if a.IsDevice {
		return a.DeviceName
	}
	return strings.TrimSpace(name)
}

type clipboardHandoff struct {
	ItemID        string   `json:"item_id"`
	AttachmentID  string   `json:"attachment_id"`
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	SourceDevice  string   `json:"source_device"`
	Kind          string   `json:"kind"`
	Preview       string   `json:"preview"`
	Trusted       bool     `json:"trusted"`
}

func (s *Server) publishClipboard(r *http.Request, auth AuthInfo, item *model.Item, source string, fileIDs []string) bool {
	if source == "" || (fileIDs != nil && len(fileIDs) == 0) {
		return false
	}
	p := clipboardHandoff{ItemID: item.ID, SourceDevice: source, Trusted: auth.IsDevice || auth.LocalOwner}
	selected := make(map[string]bool, len(fileIDs))
	for _, id := range fileIDs {
		selected[id] = true
	}
	var preview string
	for _, file := range item.Attachments {
		if fileIDs != nil && !selected[file.ID] {
			continue
		}
		delete(selected, file.ID)
		p.AttachmentIDs = append(p.AttachmentIDs, file.ID)
		p.Kind = "file"
		if file.Kind == "image" && len(p.AttachmentIDs) == 1 {
			p.Kind = "image"
		}
		if len(p.AttachmentIDs) == 1 {
			preview = file.Filename
		}
	}
	if len(selected) > 0 {
		return false
	}
	switch {
	case len(p.AttachmentIDs) == 1:
		p.AttachmentID = p.AttachmentIDs[0]
	case len(p.AttachmentIDs) > 1:
		preview = "Multiple files"
	default:
		p.Kind = "text"
		preview = strings.TrimSpace(item.Body)
		if len(item.Links) > 0 && (preview == "" || preview == item.Links[0].URL) {
			p.Kind = "link"
			preview = item.Links[0].URL
		}
		if preview == "" {
			return false
		}
	}
	count := 0
	for i := range preview {
		if count == 120 {
			preview = preview[:i]
			break
		}
		count++
	}
	p.Preview = preview
	// Never append handoffs to the replay log. Reconnecting must not replace the clipboard.
	s.bus.Publish(&model.Event{
		Type: "clipboard.handoff", ChannelID: item.ChannelID, ItemID: item.ID, ActorID: auth.ActorID,
		ClientID: r.Header.Get("X-Wzyrm-Client"), Timestamp: time.Now().UTC(), Payload: p,
	})
	return true
}

func (s *Server) handleSendClipboard(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:read")
	if !ok {
		return
	}
	if !auth.IsDevice && !auth.LocalOwner {
		writeError(w, http.StatusForbidden, "Pair this device before sending to another clipboard.")
		return
	}
	var req struct {
		SourceDevice  string   `json:"source_device"`
		AttachmentID  string   `json:"attachment_id"`
		AttachmentIDs []string `json:"attachment_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.AttachmentID != "" {
		if req.AttachmentIDs != nil {
			writeError(w, http.StatusBadRequest, "Use attachment_id or attachment_ids, not both.")
			return
		}
		req.AttachmentIDs = []string{req.AttachmentID}
	}
	if req.SourceDevice == "" {
		req.SourceDevice = r.Header.Get("X-Device-Name")
	}
	item, err := s.db.GetItem(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	if !s.publishClipboard(r, auth, item, auth.sourceName(req.SourceDevice), req.AttachmentIDs) {
		writeError(w, http.StatusBadRequest, "Choose a file or text from this post and give your device a name.")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
