package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// readStatic returns an embedded asset with CRLF line endings normalized to LF: Windows checkouts
// may convert the assets, and the checks use "\n".
func readStatic(t *testing.T, name string) string {
	t.Helper()
	data, err := staticFS.ReadFile("static/" + name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// isolateStaticOverrides keeps Handler() on the embedded assets: ORBIT_STATIC_DIR or an installed
// %LOCALAPPDATA%\Orbit\static would otherwise be served instead of the code under test.
func isolateStaticOverrides(t *testing.T) {
	t.Helper()
	t.Setenv("ORBIT_STATIC_DIR", "")
	t.Setenv("LOCALAPPDATA", "")
}

func TestHandler(t *testing.T) {
	isolateStaticOverrides(t)
	h := Handler()

	paths := []string{
		"/",
		"/xterm.js",
		"/marked.min.js",
		"/css/base.css",
		"/css/layout.css",
		"/css/bubbles.css",
		"/css/terminal.css",
		"/css/views.css",
		"/css/calendar.css",
		"/css/modals.css",
		"/css/responsive.css",
		"/js/state.js",
		"/js/terminal.js",
		"/js/workspaces.js",
		"/js/actions.js",
		"/js/views.js",
		"/js/calendar.js",
		"/js/palette.js",
		"/js/system.js",
		"/js/app.js",
		"/js/projects.js",
		"/js/project-sidebar.js",
		"/js/sidebar-resize.js",
		"/css/projects.css",
		"/js/github.js",
		"/css/github.css",
	}

	for _, p := range paths {
		req := httptest.NewRequest("GET", p, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("expected status 200 for %s, got %d", p, rec.Code)
		}
	}
}

// The "PR abierta" status must be wired in the status config, its badge style
// and both pickers (the bubble card menu and the new-bubble wizard).
func TestPROpenStatusIsWired(t *testing.T) {
	isolateStaticOverrides(t)
	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for %s, got %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	checks := map[string][]string{
		"/js/state.js":     {"'pr_open':", "class: 'pr_open'"},
		"/css/bubbles.css": {".badge-task-status.pr_open"},
		"/":                {"selectTaskStatus('pr_open')", `<option value="pr_open">`},
	}
	for path, wants := range checks {
		body := get(path)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s should contain %q", path, want)
			}
		}
	}
}

// The GitHub PR badge ("github_prs" plugin) must be loaded, called from the card and the header,
// refreshed on the "github" hint and offered in the palette. Its text comes from GitHub, so the
// file never uses innerHTML.
func TestGitHubPRBadgeIsWired(t *testing.T) {
	isolateStaticOverrides(t)
	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for %s, got %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	checks := map[string][]string{
		"/":                 {`src="js/github.js?v=`, `href="css/github.css?v=`},
		"/js/github.js":     {"function renderBubblePRBadges", "function renderActiveBubblePRBadge", "e.stopPropagation()", "rel = 'noopener noreferrer'", "/api/github/prs/refresh"},
		"/js/workspaces.js": {"renderBubblePRBadges(container)", "renderActiveBubblePRBadge()"},
		"/js/app.js":        {"github: { running: false, again: false }", "kind === 'github'", "initGitHubPRs()"},
		"/js/palette.js":    {"Revisar PRs de GitHub", "triggerGitHubPRsRefresh()"},
		"/css/github.css":   {".badge-gh-pr.gh-open", ".badge-gh-pr.gh-draft", ".badge-gh-pr.gh-approved", ".badge-gh-pr.gh-changes", ".badge-gh-pr.gh-merged", ".badge-gh-pr.gh-closed"},
	}
	for path, wants := range checks {
		body := get(path)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s should contain %q", path, want)
			}
		}
	}
	if strings.Contains(get("/js/github.js"), "innerHTML") {
		t.Error("github.js must build the badge with textContent, never innerHTML")
	}
}

// selectBubble(id) expects a bubble id. Passing the bubble object made
// "▶ Retomar" (standup) and "🌙 Handoff" (end of day) silently do nothing.
func TestCalendarSelectsBubblesByID(t *testing.T) {
	isolateStaticOverrides(t)
	req := httptest.NewRequest("GET", "/js/calendar.js", nil)
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for calendar.js, got %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "selectBubble(target)") {
		t.Fatal("calendar.js must call selectBubble with the bubble id, not the bubble object")
	}
	if !strings.Contains(body, "selectBubble(target.id)") {
		t.Fatal("calendar.js should select the resumed bubble by id")
	}
}

func TestExtractStaticAssetsAndOverride(t *testing.T) {
	isolateStaticOverrides(t)
	tempDir := t.TempDir()
	staticDir := filepath.Join(tempDir, "static")

	if err := ExtractStaticAssets(staticDir); err != nil {
		t.Fatalf("ExtractStaticAssets failed: %v", err)
	}

	indexPath := filepath.Join(staticDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		t.Fatalf("extracted index.html does not exist: %v", err)
	}

	// Modify extracted index.html to verify hot reload
	customContent := []byte("<!DOCTYPE html><html><body>HOT_RELOAD_TEST</body></html>")
	if err := os.WriteFile(indexPath, customContent, 0644); err != nil {
		t.Fatalf("failed to write custom index.html: %v", err)
	}

	// Handler with dataDir override
	h := Handler(tempDir)
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if rec.Body.String() != string(customContent) {
		t.Errorf("expected hot reloaded body %q, got %q", string(customContent), rec.Body.String())
	}
}

// TestProjectsPanelWiring pins the projects panel to the page: its assets are linked with a cache
// buster, the handlers the markup calls exist in projects.js, and the workspaces button no longer
// uses the "Proyectos" label.
func TestProjectsPanelWiring(t *testing.T) {
	read := func(name string) string { return readStatic(t, name) }
	index := read("index.html")
	for _, want := range []string{
		`href="css/projects.css?v=`, `src="js/projects.js?v=`,
		`id="header-projects-btn"`, `id="header-projects-badge"`, `id="projects-panel"`, `id="projects-content"`,
		"⚙️ Workspaces",
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html lacks %q", want)
		}
	}
	if strings.Contains(index, "⚙️ Proyectos") || strings.Contains(read("js/workspaces.js"), "⚙️ Proyectos") {
		t.Error("the workspaces button must be labeled Workspaces")
	}

	js := read("js/projects.js")
	for _, fn := range []string{"toggleProjectsPanel", "openProjectsPanel", "closeProjectsPanel", "selectProject", "refreshProjects", "initProjectsPanel", "onProjectsBubblesChanged"} {
		if !strings.Contains(js, "function "+fn+"(") {
			t.Errorf("projects.js lacks function %s", fn)
		}
	}
	if strings.Contains(js, "innerHTML") {
		t.Error("projects.js must build the DOM with textContent only (tracker text is untrusted)")
	}
	// Only a 503 means projects.json is unavailable; other errors (401, restarts) keep the data.
	// Busy flags are per project and task; a highlight timer only clears its own highlight.
	for _, want := range []string{
		"if (res.status === 503) {", "} else if (!res.ok) {",
		"function pjBusyKey(projectId, key) {", "projectsBusy.add(pjBusyKey(",
		"if (projectFocus !== focus) return;",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("projects.js lacks %q", want)
		}
	}
	if strings.Contains(js, "projectsAvailable = res.ok") || strings.Contains(js, "projectsBusy.has(t.key)") || strings.Contains(js, "projectsBusy.add(key)") {
		t.Error("projects.js must not treat every error as unavailable nor key busy flags by task alone")
	}
	app := read("js/app.js")
	for _, want := range []string{"initProjectsPanel()", "projects: { running: false, again: false }", "refreshFromEvent('projects')"} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js lacks %q", want)
		}
	}
	if !strings.Contains(read("js/palette.js"), "Abrir proyectos") {
		t.Error("the command palette lacks «Abrir proyectos»")
	}
}

// TestProjectSidebarWiring pins the sidebar's project chips and the "Agrupar por proyecto"
// toggle: the script is linked after projects.js, the toggle is separate from the 4 sort chips,
// grouping composes with the sort (no drag while grouped), a stored "project" sort is migrated,
// and the chip click does not select the bubble underneath.
func TestProjectSidebarWiring(t *testing.T) {
	read := func(name string) string { return readStatic(t, name) }
	index := read("index.html")
	projectsAt := strings.Index(index, `src="js/projects.js?v=`)
	sidebarAt := strings.Index(index, `src="js/project-sidebar.js?v=`)
	if projectsAt < 0 || sidebarAt < projectsAt {
		t.Error("project-sidebar.js must be linked with ?v= after projects.js")
	}
	if strings.Contains(index, `sort-chip-project`) || strings.Contains(index, `setBubbleSortMode('project')`) {
		t.Error("grouping must not be a sort chip anymore")
	}
	if !strings.Contains(index, `id="btn-group-by-project" onclick="toggleGroupByProject()"`) {
		t.Error("index.html lacks the «Agrupar por proyecto» toggle")
	}
	state := read("js/state.js")
	for _, want := range []string{"GROUP_BY_PROJECT_KEY = 'orbit.sidebar.groupByProject'", "if (bubbleSortMode === 'project') {", "bubbleSortMode = 'alpha';"} {
		if !strings.Contains(state, want) {
			t.Errorf("state.js lacks the grouping state/migration %q", want)
		}
	}

	sidebar := read("js/project-sidebar.js")
	for _, fn := range []string{"setProjectSidebarData", "projectChipHtml", "renderProjectGroupedHtml", "toggleProjectGroup", "onBubbleProjectChipClick"} {
		if !strings.Contains(sidebar, "function "+fn+"(") {
			t.Errorf("project-sidebar.js lacks function %s", fn)
		}
	}
	if !strings.Contains(sidebar, "e.stopPropagation()") || !strings.Contains(sidebar, "projectSafeColor(") {
		t.Error("the chip must stop propagation and colors must go through projectSafeColor")
	}

	ws := read("js/workspaces.js")
	for _, want := range []string{
		"if (groupBubblesByProject && typeof renderProjectGroupedHtml === 'function')",
		"renderProjectGroupedHtml(filtered, renderBubbleCardHtml)", "projectChipHtml(b)",
		"function toggleGroupByProject(", "return bubbleSortMode === 'custom' && !groupBubblesByProject;",
		"['alpha', 'priority', 'status', 'custom'].forEach",
	} {
		if !strings.Contains(ws, want) {
			t.Errorf("workspaces.js lacks %q", want)
		}
	}
	// Every drag handler goes through the same gate.
	if strings.Contains(ws, "if (bubbleSortMode !== 'custom'") {
		t.Error("drag handlers must use bubbleDragEnabled()")
	}
	projects := read("js/projects.js")
	for _, want := range []string{"function openProjectAtTask(", "setProjectSidebarData(projectsList, links)", "function projectSafeColor("} {
		if !strings.Contains(projects, want) {
			t.Errorf("projects.js lacks %q", want)
		}
	}
	// Cards keep the same gap when grouped.
	if css := read("css/projects.css"); !strings.Contains(css, "gap: var(--bubble-card-gap, 8px)") {
		t.Error("grouped sections must use the list's card gap")
	}
}

// TestSidebarResizeWiring pins the resizable sidebar: the handle sits between the sidebar and the
// main area, the script is loaded before app.js (which initializes it), the drag disables text
// selection and iframes, and the handle is hidden where the sidebar is stacked (mobile).
func TestSidebarResizeWiring(t *testing.T) {
	read := func(name string) string { return readStatic(t, name) }
	index := read("index.html")
	aside, handle, main := strings.Index(index, "</aside>"), strings.Index(index, `id="sidebar-resizer"`), strings.Index(index, `<main class="main-workspace"`)
	if handle < 0 || handle < aside || handle > main || !strings.Contains(index, `role="separator"`) {
		t.Error("the sidebar handle must sit between the sidebar and the main area, as a separator")
	}
	resizeAt, appAt := strings.Index(index, `src="js/sidebar-resize.js?v=`), strings.Index(index, `src="js/app.js?v=`)
	if resizeAt < 0 || resizeAt > appAt {
		t.Error("sidebar-resize.js must be linked with ?v= before app.js")
	}
	if !strings.Contains(read("js/app.js"), "initSidebarResize();") {
		t.Error("app.js must initialize the sidebar handle")
	}

	js := read("js/sidebar-resize.js")
	for _, want := range []string{
		"SIDEBAR_MIN_WIDTH = 240", "SIDEBAR_MAX_WIDTH = 640", "SIDEBAR_MAX_VIEWPORT = 0.5", "SIDEBAR_COLLAPSE_AT = 160",
		"'orbit.sidebar.width'", "setProperty('--sidebar-width'", "requestAnimationFrame(", "toggleSidebar()",
		"addEventListener('dblclick'", "function refitMainArea(", "fitActiveTerminal()", "updateSplitDimensions()",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("sidebar-resize.js lacks %q", want)
		}
	}
	css := read("css/layout.css")
	for _, want := range []string{"body.is-resizing-sidebar iframe {\n    pointer-events: none;", "user-select: none;", ".sidebar.collapsed + .sidebar-resizer", "cursor: col-resize;"} {
		if !strings.Contains(css, want) {
			t.Errorf("layout.css lacks %q", want)
		}
	}
	if i := strings.Index(css, "@media (max-width: 768px)"); i < 0 || !strings.Contains(css[i:], ".sidebar-resizer {\n        display: none;") {
		t.Error("the handle must be hidden on the stacked (mobile) layout")
	}
}

// The "📋 Tarea" tab: its markup, assets and hooks, and the safe Markdown renderer it relies on
// (the sheet can carry text pasted from an external tracker).
func TestTaskDocTabIsWired(t *testing.T) {
	isolateStaticOverrides(t)
	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for %s, got %d", path, rec.Code)
		}
		return strings.ReplaceAll(rec.Body.String(), "\r\n", "\n")
	}
	checks := map[string][]string{
		"/": {`id="tab-btn-task" onclick="switchWorkspaceTab('task')"`, `id="tab-pane-task"`, `id="taskdoc-main"`,
			`id="taskdoc-side"`, `src="js/taskdoc.js?v=`, `href="css/taskdoc.css?v=`},
		"/js/taskdoc.js": {"function loadTaskDoc", "function onTaskDocChanged", "/task${path}", "`/checkboxes/${index}`", "'/sections/notes'",
			"html(token) { return escapeHtml(", "taskDocSafeUrl(token.href)", "rel=\"noopener noreferrer\"",
			"boxes.length === doc.checkboxes", "baseHash"},
		"/js/workspaces.js": {"} else if (tab === 'task') {\n        loadTaskDoc();", "} else if (activeTab === 'task') {\n        loadTaskDoc();"},
		"/js/app.js":        {"taskdoc: { running: false, again: false }", "else if (kind === 'taskdoc') onTaskDocChanged();"},
		"/css/taskdoc.css":  {".taskdoc-layout", ".taskdoc-side", ".taskdoc-editor", ".taskdoc-check"},
	}
	for path, wants := range checks {
		body := get(path)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s should contain %q", path, want)
			}
		}
	}
	// Ids reach handlers through data-* attributes: an HTML-escaped value inside inline JavaScript
	// is decoded back before the handler runs.
	taskJS := get("/js/taskdoc.js")
	if regexp.MustCompile(`on\w+="[^"]*\$\{`).MatchString(taskJS) {
		t.Error("taskdoc.js must not interpolate values into inline event handlers")
	}
	for _, want := range []string{`data-project="${escapeHtml(link.projectId)}"`, "openProjectAtTask(projectLink.dataset.project, projectLink.dataset.task)",
		"baseHash: taskDocState.editBaseHash", "baseHash: taskDocState.notesBaseHash", "taskDocBoxText(input.closest('li'))"} {
		if !strings.Contains(taskJS, want) {
			t.Errorf("taskdoc.js should contain %q", want)
		}
	}
	index := get("/")
	taskAt, appAt := strings.Index(index, `src="js/taskdoc.js?v=`), strings.Index(index, `src="js/app.js?v=`)
	if taskAt < 0 || appAt < 0 || taskAt > appAt {
		t.Error("taskdoc.js must load before app.js, which calls it on the taskdoc hint")
	}
}

// The VPN widget shows every state the server reports: "Disconnecting" keeps the button disabled
// like "Connecting", and "Error" shows the reason instead of a plain "Desconectada".
func TestVPNStatesAreWired(t *testing.T) {
	system := readStatic(t, "js/system.js")
	for _, want := range []string{
		`vpn.state === "Connecting" || vpn.state === "Disconnecting"`,
		`"VPN: Desconectando..."`,
		`vpn.state === "Error"`,
		`vpn.error || "Windscribe no respondió"`,
	} {
		if !strings.Contains(system, want) {
			t.Errorf("system.js should contain %q", want)
		}
	}
	if !strings.Contains(readStatic(t, "css/bubbles.css"), ".vpn-dot.error") {
		t.Error("bubbles.css should style .vpn-dot.error")
	}
}

// "Buscar actualización" lives in the System menu, next to Doctor and Plugins, with a dot on the
// System button when a new version is available. The resource monitor no longer carries it (nor the
// Doctor button, already in the System menu).
func TestUpdateCheckLivesInTheSystemMenu(t *testing.T) {
	index := readStatic(t, "index.html")
	menuStart := strings.Index(index, `id="sys-dropdown-menu"`)
	menuEnd := strings.Index(index, `Recargar Cockpit`)
	item := strings.Index(index, `id="sys-menu-update"`)
	if menuStart < 0 || menuEnd < menuStart || item < menuStart || item > menuEnd {
		t.Error("the update item must be inside the System menu")
	}
	for _, want := range []string{
		`onclick="checkUpdatesFromMenu()"`,
		`id="sys-menu-update-sub"`,
		`id="sys-menu-update-badge" hidden>NUEVA<`,
		`id="sys-menu-update-dot"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html should contain %q", want)
		}
	}
	for _, gone := range []string{`btn-check-update-stats`, `btn-open-doctor`} {
		if strings.Contains(index, gone) {
			t.Errorf("index.html still has %s in the resource monitor", gone)
		}
	}

	system := readStatic(t, "js/system.js")
	for _, want := range []string{"function checkUpdatesFromMenu()", "function renderUpdateMenuState(data)", "renderUpdateMenuState(data);"} {
		if !strings.Contains(system, want) {
			t.Errorf("system.js should contain %q", want)
		}
	}
	if strings.Contains(system, "btn-check-update-stats") {
		t.Error("system.js still looks for the removed button")
	}
	if css := readStatic(t, "css/layout.css"); !strings.Contains(css, ".sys-update-dot[hidden]") || !strings.Contains(css, ".item-badge.badge-update") {
		t.Error("layout.css should style the update dot (hidden by default) and the NUEVA badge")
	}
}

// Per-workspace AI agents configuration must be wired across the workspace modal, toolbar buttons,
// empty terminal state, launchers, command palette, and handoff modal.
func TestWorkspaceAgentsAreWired(t *testing.T) {
	read := func(name string) string { return readStatic(t, name) }
	index := read("index.html")
	for _, want := range []string{
		`id="btn-spawn-claude"`,
		`id="btn-spawn-agy"`,
		`id="ws-input-agent-claude"`,
		`id="ws-input-agent-agy"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html should contain %q", want)
		}
	}

	ws := read("js/workspaces.js")
	for _, want := range []string{
		"function getWorkspaceAllowedAgents(",
		"function isAgentAllowedForBubble(",
		"function getDefaultAgentForBubble(",
		"function renderWorkspaceAgentsBadgesHtml(",
		"btn-spawn-claude",
		"btn-spawn-agy",
		"allowedAgents: allowedAgents",
	} {
		if !strings.Contains(ws, want) {
			t.Errorf("workspaces.js should contain %q", want)
		}
	}

	actions := read("js/actions.js")
	for _, want := range []string{
		"isAgentAllowedForBubble(currentBubble, 'claude')",
		"isAgentAllowedForBubble(currentBubble, 'agy')",
	} {
		if !strings.Contains(actions, want) {
			t.Errorf("actions.js should contain %q", want)
		}
	}

	term := read("js/terminal.js")
	for _, want := range []string{
		"isAgentAllowedForBubble(currentBubble, 'claude')",
		"isAgentAllowedForBubble(currentBubble, 'agy')",
	} {
		if !strings.Contains(term, want) {
			t.Errorf("terminal.js should contain %q", want)
		}
	}

	palette := read("js/palette.js")
	for _, want := range []string{
		"allowClaudePalette",
		"allowAgyPalette",
	} {
		if !strings.Contains(palette, want) {
			t.Errorf("palette.js should contain %q", want)
		}
	}
}

func TestNotesTabIsWired(t *testing.T) {
	isolateStaticOverrides(t)
	get := func(path string) string {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200 for %s, got %d", path, rec.Code)
		}
		return strings.ReplaceAll(rec.Body.String(), "\r\n", "\n")
	}
	checks := map[string][]string{
		"/": {`id="tab-btn-notes" onclick="switchWorkspaceTab('notes')"`, `id="tab-pane-notes"`, `id="notes-list"`,
			`id="notes-body"`, `id="notes-search-input"`, `data-notes-action="new"`, `id="header-notes-btn" onclick="openNotesView()"`, `data-notes-action="close"`, `src="js/notes.js?v=`, `href="css/notes.css?v=`},
		"/js/notes.js": {"function loadNotesView", "function onNotesChanged", "'/api/notes'", "baseHash: notesState.editBaseHash",
			"taskDocRender(n.body)", "r.status === 409", `data-note-id="${escapeHtml(n.id)}"`,
			"selectNote(item.dataset.noteId)", "toggleNotesTag(tag.dataset.tag)", "function openNotesView", "cont.classList.add('notes-only')"},
		"/js/workspaces.js": {"} else if (tab === 'notes') {\n        loadNotesView();", "activeCont.classList.remove('notes-only');"},
		"/js/app.js":        {"notes: { running: false, again: false }", "else if (kind === 'notes') onNotesChanged();", "refreshFromEvent('notes');"},
		"/js/palette.js":    {"openNotesView()"},
		"/css/notes.css":    {".notes-layout", ".notes-sidebar", ".notes-item.active", ".notes-tag.active", ".notes-edit-banner", "#active-bubble-container.notes-only .workspace-tabs-bar"},
	}
	for path, wants := range checks {
		body := get(path)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s should contain %q", path, want)
			}
		}
	}
	// Note ids and tags come from files and agents: they reach handlers through data-* attributes,
	// never interpolated into inline event handlers.
	notesJS := get("/js/notes.js")
	if regexp.MustCompile(`on\w+="[^"]*\$\{`).MatchString(notesJS) {
		t.Error("notes.js must not interpolate values into inline event handlers")
	}
	index := get("/")
	taskAt, notesAt, appAt := strings.Index(index, `src="js/taskdoc.js?v=`), strings.Index(index, `src="js/notes.js?v=`), strings.Index(index, `src="js/app.js?v=`)
	if taskAt < 0 || notesAt < 0 || appAt < 0 || notesAt < taskAt || notesAt > appAt {
		t.Error("notes.js must load after taskdoc.js (it reuses its renderer) and before app.js (which calls it on the notes hint)")
	}
}
