package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"orbit/internal/bubble"
	"orbit/internal/project"
)

const (
	projectsBodyLimit = 2 << 20 // a full definition with up to 1000 tasks
	projectsMaxSync   = 1000
)

var projectPriority = regexp.MustCompile(`^P[0-3]$`)

// newProjectManager opens the projects store and publishes a "projects" hint on every change. It
// returns nil (feature unavailable, file left untouched) when the store cannot be read.
func newProjectManager(dataDir string, events *eventHub) *project.Manager {
	mgr, err := project.NewManager(dataDir)
	if err != nil {
		log.Printf("[projects] proyectos desactivados: %v", err)
		return nil
	}
	mgr.SetOnChange(func() { events.publish(eventKindProjects) })
	return mgr
}

func (s *Server) projectsAvailable(w http.ResponseWriter) bool {
	if s.projectMgr == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"error": "los proyectos no están disponibles: projects.json no se pudo leer; revisa el log del daemon"})
		return false
	}
	return true
}

func writeProjectError(w http.ResponseWriter, err error) {
	var ve *project.ValidationError
	code := http.StatusInternalServerError
	switch {
	case errors.As(err, &ve):
		code = http.StatusBadRequest
	case errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrTaskNotFound):
		code = http.StatusNotFound
	case errors.Is(err, project.ErrExists):
		code = http.StatusConflict
	}
	writeJSONStatus(w, code, map[string]any{"error": err.Error()})
}

func decodeProjectBody(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, projectsBodyLimit)).Decode(v); err != nil {
		return errors.New("cuerpo JSON inválido: " + err.Error())
	}
	return nil
}

// projectViewOptions gathers the bubbles of the project's workspace and how a new one would be
// named, for project.Compute.
func (s *Server) projectViewOptions(p project.Project) project.ViewOptions {
	return s.projectViewOptionsWith(p, s.bubbleMgr.ListBubbles())
}

// projectViewOptionsWith is projectViewOptions over an already listed set of bubbles (the list
// endpoint lists them once for every project).
func (s *Server) projectViewOptionsWith(p project.Project, all []*bubble.Bubble) project.ViewOptions {
	opts := project.ViewOptions{Today: project.Today(time.Now())}
	ws, ok := s.bubbleMgr.LookupWorkspace(p.Workspace)
	if !ok {
		return opts
	}
	opts.WorkspaceFound = true
	opts.Bubbles = projectBubbles(ws, all)
	opts.Plan = func(taskID string, ph project.Phase) (string, string) {
		return bubble.PlannedBranch(ws.Type, taskID, ph.BranchPrefix), bubble.PlannedBase(ws, ph.BaseBranch)
	}
	return opts
}

// projectBubbles keeps the bubbles of workspace ws, in the shape the project package matches.
func projectBubbles(ws bubble.WorkspaceInfo, all []*bubble.Bubble) []project.BubbleInfo {
	var out []project.BubbleInfo
	for _, b := range all {
		if !b.InWorkspace(ws) {
			continue
		}
		out = append(out, project.BubbleInfo{
			ID: b.ID, Name: b.Name, Branch: b.Branch, Path: b.Path, DevRunning: b.DevRunning, IsWorktree: b.IsWorktree,
		})
	}
	return out
}

func (s *Server) writeProjectView(w http.ResponseWriter, code int, p project.Project) {
	writeJSONStatus(w, code, project.Compute(p, s.projectViewOptions(p)))
}

// resolveProjectWorkspace checks that def's workspace is registered and stores its canonical ID.
func (s *Server) resolveProjectWorkspace(def *project.Definition) error {
	id := strings.TrimSpace(def.Workspace)
	if id == "" {
		return nil // buildProject reports the missing field
	}
	ws, ok := s.bubbleMgr.LookupWorkspace(id)
	if !ok {
		return errors.New("workspace no encontrado: " + id + " (los IDs válidos los da GET /api/workspaces o la tool list_workspaces)")
	}
	def.Workspace = ws.ID
	return nil
}

// handleListProjects lists project summaries (?workspace= filters), the number of tasks ready to
// start across them (the header badge) and bubbleLinks, which bubble belongs to which project task
// (the sidebar). One call serves the whole page, refreshed on the "projects" and "bubbles" hints.
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	filter := strings.TrimSpace(r.URL.Query().Get("workspace"))
	all := s.bubbleMgr.ListBubbles() // in memory, listed once for every project: no git call
	out := make([]project.Summary, 0)
	links := make([]project.BubbleLink, 0)
	linked := map[string]bool{}
	ready := 0
	for _, p := range s.projectMgr.List() { // by name: a bubble two projects match keeps the first
		if filter != "" && !strings.EqualFold(p.Workspace, filter) {
			continue
		}
		opts := s.projectViewOptionsWith(p, all)
		sum := project.Summarize(p, opts) // with bubbles: a task that has one is not ready
		ready += sum.Totals.Ready
		out = append(out, sum)
		for _, l := range project.Links(p, opts.Bubbles) {
			if !linked[l.BubbleID] {
				linked[l.BubbleID] = true
				links = append(links, l)
			}
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"projects":    out,
		"readyCount":  ready,
		"bubbleLinks": links,
	})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	var def project.Definition
	if err := decodeProjectBody(r, &def); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.resolveProjectWorkspace(&def); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, err := s.projectMgr.Create(def, time.Now())
	if err != nil {
		writeProjectError(w, err)
		return
	}
	s.writeProjectView(w, http.StatusCreated, p)
}

func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	p, ok := s.projectMgr.Get(r.PathValue("id"))
	if !ok {
		writeProjectError(w, project.ErrNotFound)
		return
	}
	s.writeProjectView(w, http.StatusOK, p)
}

// handleReplaceProject replaces a project's definition (re-import). Tasks that already existed keep
// their wait and notes unless the body sets them, and their status when the body omits it.
func (s *Server) handleReplaceProject(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	var def project.Definition
	if err := decodeProjectBody(r, &def); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if err := s.resolveProjectWorkspace(&def); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, err := s.projectMgr.Replace(r.PathValue("id"), def, time.Now())
	if err != nil {
		writeProjectError(w, err)
		return
	}
	s.writeProjectView(w, http.StatusOK, p)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	if err := s.projectMgr.Delete(r.PathValue("id")); err != nil {
		writeProjectError(w, err)
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{"ok": true})
}

// handlePatchProjectTask updates some fields of a task: status, externalStatus, title, summary,
// url, priority, notes, dependsOn and wait ({"reason","until"}; null clears it).
func (s *Server) handlePatchProjectTask(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	var patch project.TaskPatch
	if err := decodeProjectBody(r, &patch); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, err := s.projectMgr.PatchTask(r.PathValue("id"), r.PathValue("key"), patch, time.Now())
	if err != nil {
		writeProjectError(w, err)
		return
	}
	s.writeProjectView(w, http.StatusOK, p)
}

// handleSyncProject applies the statuses an agent read from the external tracker:
// {"tasks":[{"key"|"externalId", "status", "externalStatus", "title"?, "url"?}]}.
func (s *Server) handleSyncProject(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	var body struct {
		Tasks []project.SyncItem `json:"tasks"`
	}
	if err := decodeProjectBody(r, &body); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if len(body.Tasks) > projectsMaxSync {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "demasiadas tareas en un solo sync (máx. 1000)"})
		return
	}
	p, results, err := s.projectMgr.Sync(r.PathValue("id"), body.Tasks, time.Now())
	if err != nil {
		writeProjectError(w, err)
		return
	}
	counts := map[string]int{project.SyncUpdated: 0, project.SyncNotFound: 0, project.SyncInvalid: 0}
	for _, res := range results {
		counts[res.Result]++
	}
	view := project.Compute(p, s.projectViewOptions(p)) // readiness depends on the bubbles too
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"results":    results,
		"counts":     counts,
		"lastSyncAt": p.LastSyncAt,
		"readyTasks": view.ReadyTasks,
		"totals":     view.Totals,
	})
}

// handleStartProjectTask creates the bubble of a task in the project's workspace, with the
// branch prefix and base of its phase. Optional body: {"spawnSession", "sessionRole", "useSlim"}.
func (s *Server) handleStartProjectTask(w http.ResponseWriter, r *http.Request) {
	if !s.projectsAvailable(w) {
		return
	}
	var opts struct {
		SpawnSession bool   `json:"spawnSession"`
		SessionRole  string `json:"sessionRole"`
		UseSlim      *bool  `json:"useSlim"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&opts); err != nil && !errors.Is(err, io.EOF) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "cuerpo inválido: se espera {\"spawnSession\", \"sessionRole\", \"useSlim\"}"})
		return
	}

	p, ok := s.projectMgr.Get(r.PathValue("id"))
	if !ok {
		writeProjectError(w, project.ErrNotFound)
		return
	}
	task, ok := p.FindTask(r.PathValue("key"))
	if !ok {
		writeProjectError(w, project.ErrTaskNotFound)
		return
	}
	if task.External {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "la tarea " + task.Key + " es externa al proyecto: no se le crea bubble"})
		return
	}
	ws, ok := s.bubbleMgr.LookupWorkspace(p.Workspace)
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"error": "el workspace " + p.Workspace + " del proyecto no está registrado en Orbit"})
		return
	}

	if opts.SpawnSession {
		resolvedRole, err := ws.ResolveSessionRole(opts.SessionRole)
		if err != nil {
			writeJSONStatus(w, http.StatusForbidden, map[string]any{"error": err.Error()})
			return
		}
		opts.SessionRole = resolvedRole
	}

	inFlight := p.ID + "/" + strings.ToLower(task.Key)
	if _, busy := s.projectStarts.LoadOrStore(inFlight, true); busy {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": "ya se está creando la bubble de " + task.Key})
		return
	}
	defer s.projectStarts.Delete(inFlight)

	token := task.BranchToken()
	if b := project.MatchTaskBubble(task, s.projectViewOptions(p).Bubbles); b != nil {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"error": "la tarea " + task.Key + " ya tiene la bubble " + b.Name + " (" + b.Branch + ")", "bubble": b})
		return
	}

	phase, _ := p.FindPhase(task.PhaseID)
	req := bubble.CreateBubbleRequest{
		Workspace:       ws.Type,
		TaskID:          token,
		BaseBranch:      phase.BaseBranch,
		BranchPrefix:    phase.BranchPrefix,
		UseSlim:         opts.UseSlim == nil || *opts.UseSlim,
		IsWorktree:      true,
		TaskStatus:      "in_progress",
		TaskDescription: projectTaskBriefing(p, phase, task),
		SpawnSession:    opts.SpawnSession,
		SessionRole:     opts.SessionRole,
	}
	if projectPriority.MatchString(strings.ToUpper(task.Priority)) {
		req.Priority = strings.ToUpper(task.Priority)
	}
	b, err := s.bubbleMgr.CreateBubble(req)
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if req.SpawnSession {
		s.spawnBubbleSession(b, req.SessionRole)
	}
	s.events.publish(eventKindProjects) // the task now shows its bubble
	writeJSONStatus(w, http.StatusCreated, map[string]any{"task": task.Key, "bubble": b})
}

// projectTaskBriefing is the objective written to the bubble's TASK.md.
func projectTaskBriefing(p project.Project, phase project.Phase, t project.Task) string {
	var b strings.Builder
	b.WriteString("**")
	if t.ExternalID != "" {
		b.WriteString(t.ExternalID + " · ")
	}
	b.WriteString(t.Title + "**\n")
	if t.Summary != "" {
		b.WriteString("\n" + t.Summary + "\n")
	}
	if t.URL != "" {
		b.WriteString("\nTicket: " + t.URL + "\n")
	}
	b.WriteString("\nProyecto: " + p.Name + " · Clave: " + t.Key)
	if phase.Name != "" {
		b.WriteString(" · Fase: " + phase.Name)
	}
	if len(t.DependsOn) > 0 {
		b.WriteString(" · Depende de: " + strings.Join(t.DependsOn, ", "))
	}
	b.WriteString("\n")
	return b.String()
}
