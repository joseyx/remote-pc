package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandler(t *testing.T) {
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
		"/css/projects.css",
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

func TestExtractStaticAssetsAndOverride(t *testing.T) {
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
	read := func(name string) string {
		data, err := staticFS.ReadFile("static/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(data)
	}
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
