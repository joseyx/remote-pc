package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"orbit/internal/notes"
)

// Personal notes (the "💡 Notas" tab and the MCP note tools):
//
//	GET    /api/notes?q=&tag=&title=   {notes:[summary], tags:[{name,count}], dir}
//	POST   /api/notes                  {title, body?, tags?}                     201 {note}
//	GET    /api/notes/{id}             {note}
//	PUT    /api/notes/{id}             {title?, body?, tags?, baseHash?}         {note}
//	POST   /api/notes/{id}/append      {text, tags?}                             {note}
//	DELETE /api/notes/{id}                                                       {ok}
//
// title= lists only the note with that exact title (ignoring case and accents). baseHash is the
// "hash" of the version the caller read; when the file changed meanwhile (an agent appended a tip,
// another window saved) nothing is written and the answer is 409 with the current note.

// notesBodyLimit bounds a request: the largest note plus room for the JSON around it.
const notesBodyLimit = notes.MaxBody*2 + 8192

// newNotesManager opens <dataDir>/notes and publishes a "notes" hint on every change. It returns
// nil (feature unavailable) when the folder cannot be created.
func newNotesManager(dataDir string, events *eventHub) *notes.Manager {
	mgr, err := notes.NewManager(filepath.Join(dataDir, "notes"))
	if err != nil {
		log.Printf("[notes] notas desactivadas: %v", err)
		return nil
	}
	mgr.SetOnChange(func() { events.publish(eventKindNotes) })
	return mgr
}

func (s *Server) notesAvailable(w http.ResponseWriter) bool {
	if s.notesMgr == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"error": "las notas no están disponibles: no se pudo crear su carpeta; revisa el log del daemon"})
		return false
	}
	return true
}

func writeNoteError(w http.ResponseWriter, n notes.Note, err error) {
	var ve *notes.ValidationError
	switch {
	case errors.As(err, &ve):
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	case errors.Is(err, notes.ErrNotFound):
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, notes.ErrConflict):
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": err.Error(), "note": n})
	default:
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

func decodeNoteBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, notesBodyLimit)).Decode(v); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "cuerpo JSON inválido: " + err.Error()})
		return false
	}
	return true
}

func (s *Server) handleListNotes(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	q := r.URL.Query()
	if title := strings.TrimSpace(q.Get("title")); title != "" {
		out := make([]notes.Note, 0, 1)
		n, ok, err := s.notesMgr.FindByTitle(title)
		if err != nil {
			writeNoteError(w, n, err)
			return
		}
		if ok {
			out = append(out, n)
		}
		writeJSONStatus(w, http.StatusOK, map[string]any{"notes": out, "dir": s.notesMgr.Dir()})
		return
	}
	list, tags, err := s.notesMgr.List(q.Get("q"), q.Get("tag"))
	if err != nil {
		writeNoteError(w, notes.Note{}, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"notes": list, "tags": tags, "dir": s.notesMgr.Dir()})
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	var body struct {
		Title string   `json:"title"`
		Body  string   `json:"body"`
		Tags  []string `json:"tags"`
	}
	if !decodeNoteBody(w, r, &body) {
		return
	}
	n, err := s.notesMgr.Create(notes.Input{Title: body.Title, Body: body.Body, Tags: body.Tags})
	if err != nil {
		writeNoteError(w, n, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, map[string]any{"note": n})
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	n, err := s.notesMgr.Get(r.PathValue("id"))
	if err != nil {
		writeNoteError(w, n, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"note": n})
}

func (s *Server) handleUpdateNote(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	var body struct {
		Title    *string   `json:"title"`
		Body     *string   `json:"body"`
		Tags     *[]string `json:"tags"`
		BaseHash string    `json:"baseHash"`
	}
	if !decodeNoteBody(w, r, &body) {
		return
	}
	if body.Title == nil && body.Body == nil && body.Tags == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "no hay nada que actualizar: envía title, body o tags"})
		return
	}
	n, err := s.notesMgr.Update(r.PathValue("id"), body.BaseHash, notes.Patch{Title: body.Title, Body: body.Body, Tags: body.Tags})
	if err != nil {
		writeNoteError(w, n, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"note": n})
}

func (s *Server) handleAppendNote(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	var body struct {
		Text string   `json:"text"`
		Tags []string `json:"tags"`
	}
	if !decodeNoteBody(w, r, &body) {
		return
	}
	n, err := s.notesMgr.Append(r.PathValue("id"), body.Text, body.Tags)
	if err != nil {
		writeNoteError(w, n, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"note": n})
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	if !s.notesAvailable(w) {
		return
	}
	if err := s.notesMgr.Delete(r.PathValue("id")); err != nil {
		writeNoteError(w, notes.Note{}, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"ok": true})
}
