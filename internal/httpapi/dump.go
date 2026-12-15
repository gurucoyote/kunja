package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/gurucoyote/kronach/internal/tracker"
)

// maxImportBytes bounds a dump upload. A two-person tracker is tiny; 64 MiB
// leaves plenty of room for history while keeping memory bounded.
const maxImportBytes = 64 << 20

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	if !actor.IsAdmin {
		writeError(w, tracker.ErrForbidden)
		return
	}
	dump, err := s.Store.ExportDump(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	filename := "kronach-export-" + s.Now().UTC().Format("20060102-150405") + ".json"
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dump); err != nil {
		// Headers are already sent; nothing useful can be written now.
		return
	}
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	if !actor.IsAdmin {
		writeError(w, tracker.ErrForbidden)
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxImportBytes)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	var dump tracker.Dump
	if err := dec.Decode(&dump); err != nil {
		writeError(w, fmt.Errorf("%w: invalid export file: %v", tracker.ErrInvalid, err))
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeError(w, fmt.Errorf("%w: invalid export file: trailing data", tracker.ErrInvalid))
		return
	}
	if err := s.Store.ImportDump(r.Context(), dump); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "imported",
		"counts": dump.Counts(),
	})
}
