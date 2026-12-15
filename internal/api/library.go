package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
)

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	s.listFiles(w, r, false)
}

func (s *Server) handleAudio(w http.ResponseWriter, r *http.Request) {
	s.listFiles(w, r, true)
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request, audio bool) {
	channels, ok := readableChannels(w, r)
	if !ok {
		return
	}
	p := r.URL.Query()
	var filters db.ListItemsFilter
	applyListItemQueryParams(p, &filters)
	if p.Has("date") && (filters.After == nil || filters.Before == nil) || filters.AfterID != "" || filters.BeforeID != "" {
		writeError(w, http.StatusBadRequest, "Invalid date range.")
		return
	}
	q := db.FileQuery{
		Audio:        audio,
		ReadChannels: channels,
		Channel:      strings.TrimPrefix(strings.TrimSpace(p.Get("channel")), "#"),
		Kind:         filters.Type,
		Filename:     strings.TrimSpace(p.Get("filename")),
		After:        filters.After,
		Before:       filters.Before,
		Sort:         p.Get("sort"),
	}
	for name, dst := range map[string]*int{"limit": &q.Limit, "offset": &q.Offset} {
		if p.Has(name) {
			value, err := strconv.Atoi(p.Get(name))
			if err != nil || value < 0 || name == "limit" && (value < 1 || value > 200) {
				writeError(w, http.StatusBadRequest, "Invalid "+name+".")
				return
			}
			*dst = value
		}
	}
	if !audio {
		q.Scope = strings.TrimSpace(p.Get("q"))
		if p.Has("ext") {
			q.Extension = &filters.Ext
		}
	} else {
		q.Text = p.Get("q")
		if key := strings.TrimSpace(p.Get("key")); key != "" {
			q.Key = db.MusicalKey(key)
			if q.Key == "" {
				writeError(w, http.StatusBadRequest, "Invalid musical key.")
				return
			}
		}
		for name, dst := range map[string]**float64{"bpm_min": &q.MinBPM, "bpm_max": &q.MaxBPM} {
			if p.Has(name) {
				value, err := strconv.ParseFloat(p.Get(name), 64)
				if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
					writeError(w, http.StatusBadRequest, "Invalid BPM range.")
					return
				}
				*dst = &value
			}
		}
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&q.Estimates); err != nil {
				writeError(w, http.StatusBadRequest, "Invalid audio estimates.")
				return
			}
			for id, info := range q.Estimates {
				info.Key = db.MusicalKey(info.Key)
				if info.BPM < 20 || info.BPM > 400 {
					info.BPM = 0
				}
				if info == (db.MusicInfo{}) {
					delete(q.Estimates, id)
				} else {
					q.Estimates[id] = info
				}
			}
		}
	}
	page, err := s.db.ListFiles(r.Context(), q)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(page.Items)
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, page)
}
