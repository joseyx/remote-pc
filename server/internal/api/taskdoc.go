package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"orbit/internal/bubble"
	"orbit/internal/taskdoc"
)

// Task sheet of a bubble (its TASK.md):
//
//	GET   /api/bubbles/{id}/task                        {doc, lastHandoff?}
//	PUT   /api/bubbles/{id}/task                        {content, baseHash?}       replaces the file
//	PATCH /api/bubbles/{id}/task/sections/{section}     {body | items, append?, baseHash?}
//	POST  /api/bubbles/{id}/task/checkboxes/{index}     {checked, baseHash?}
//
// baseHash is the "hash" of the version the caller read; when it no longer matches (the agent in
// the bubble or another window saved meanwhile) nothing is written and the answer is 409 with the
// current doc. Without baseHash the change applies to the current version.

// maxTaskDocBody bounds a request: the largest TASK.md plus room for the JSON around it.
const maxTaskDocBody = taskdoc.MaxSize*2 + 4096

func (s *Server) handleGetTaskDoc(w http.ResponseWriter, r *http.Request) {
	doc, err := s.bubbleMgr.ReadTaskDoc(r.PathValue("id"))
	if err != nil {
		writeTaskDocError(w, doc, err)
		return
	}
	resp := map[string]any{"doc": doc}
	if h, ok := s.calendarMgr.LatestHandoff(doc.BubbleID); ok {
		resp["lastHandoff"] = h
	}
	writeJSONStatus(w, http.StatusOK, resp)
}

func (s *Server) handlePutTaskDoc(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content  *string `json:"content"`
		BaseHash string  `json:"baseHash"`
	}
	if !decodeTaskDocRequest(w, r, &req) {
		return
	}
	if req.Content == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "falta content"})
		return
	}
	content := strings.ReplaceAll(*req.Content, "\r\n", "\n")
	s.saveTaskDoc(w, r.PathValue("id"), req.BaseHash, func(string) (string, error) {
		return content, nil
	})
}

func (s *Server) handlePatchTaskDocSection(w http.ResponseWriter, r *http.Request) {
	section, err := taskdoc.ParseSection(r.PathValue("section"))
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	var req struct {
		Body     *string  `json:"body"`
		Items    []string `json:"items"`
		Append   bool     `json:"append"`
		BaseHash string   `json:"baseHash"`
	}
	if !decodeTaskDocRequest(w, r, &req) {
		return
	}
	switch {
	case req.Items != nil && section != taskdoc.SectionCriteria:
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "items solo se usa con la sección criteria"})
		return
	case req.Items == nil && req.Body == nil:
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "falta body (o items para criteria)"})
		return
	}
	s.saveTaskDoc(w, r.PathValue("id"), req.BaseHash, func(cur string) (string, error) {
		var body string
		if req.Items != nil {
			body = taskdoc.CriteriaBody(req.Items, cur)
		} else {
			body = *req.Body
		}
		if req.Append {
			if prev := taskdoc.SectionBody(cur, section); prev != "" {
				body = prev + "\n\n" + strings.TrimSpace(body)
			}
		}
		return taskdoc.ReplaceSection(cur, section, body)
	})
}

func (s *Server) handleToggleTaskDocCheckbox(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "índice de casilla inválido"})
		return
	}
	var req struct {
		Checked  *bool  `json:"checked"`
		BaseHash string `json:"baseHash"`
		Text     string `json:"text"` // what the page shows next to the box; must match the file's
	}
	if !decodeTaskDocRequest(w, r, &req) {
		return
	}
	if req.Checked == nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "falta checked"})
		return
	}
	s.saveTaskDoc(w, r.PathValue("id"), req.BaseHash, func(cur string) (string, error) {
		return taskdoc.ToggleCheckboxText(cur, index, *req.Checked, req.Text)
	})
}

func (s *Server) saveTaskDoc(w http.ResponseWriter, id, baseHash string, edit func(string) (string, error)) {
	doc, err := s.bubbleMgr.EditTaskDoc(id, baseHash, edit)
	if err != nil {
		writeTaskDocError(w, doc, err)
		return
	}
	s.events.publish(eventKindTaskDoc)
	writeJSONStatus(w, http.StatusOK, map[string]any{"doc": doc})
}

func decodeTaskDocRequest(w http.ResponseWriter, r *http.Request, v any) bool {
	err := json.NewDecoder(io.LimitReader(r.Body, maxTaskDocBody)).Decode(v)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "cuerpo JSON inválido"})
		return false
	}
	return true
}

func writeTaskDocError(w http.ResponseWriter, doc bubble.TaskDoc, err error) {
	switch {
	case errors.Is(err, bubble.ErrBubbleNotFound):
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case errors.Is(err, bubble.ErrTaskDocConflict), errors.Is(err, taskdoc.ErrCheckboxMismatch):
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": err.Error(), "doc": doc})
	case errors.Is(err, taskdoc.ErrUnknownSection), errors.Is(err, taskdoc.ErrCheckboxNotFound),
		errors.Is(err, taskdoc.ErrTooLarge), errors.Is(err, bubble.ErrBubbleNoFolder):
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
	default:
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}
