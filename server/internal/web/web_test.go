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
	// Serve the embedded assets, not an installed override (ORBIT_STATIC_DIR or
	// %LOCALAPPDATA%\Orbit\static).
	t.Setenv("ORBIT_STATIC_DIR", "")
	t.Setenv("LOCALAPPDATA", "")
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

// selectBubble(id) expects a bubble id. Passing the bubble object made
// "▶ Retomar" (standup) and "🌙 Handoff" (end of day) silently do nothing.
func TestCalendarSelectsBubblesByID(t *testing.T) {
	// Check the embedded calendar.js, not an installed override.
	t.Setenv("ORBIT_STATIC_DIR", "")
	t.Setenv("LOCALAPPDATA", "")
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
