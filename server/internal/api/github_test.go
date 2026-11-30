package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/githubprs"
	"orbit/internal/session"
)

// fakeGitHubCLI answers every GraphQL query with one open PR (#78) for branch "feature/demo".
type fakeGitHubCLI struct {
	calls int
	block chan struct{} // when set, every call waits for it
}

func (f *fakeGitHubCLI) Run(ctx context.Context, args []string) ([]byte, []byte, error) {
	f.calls++
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	conns := map[string]any{}
	for i := 0; i+1 < len(args); i++ {
		if args[i] != "-f" || !strings.HasPrefix(args[i+1], "h") {
			continue
		}
		kv := strings.SplitN(args[i+1], "=", 2)
		nodes := []map[string]any{}
		if kv[1] == "feature/demo" {
			nodes = append(nodes, map[string]any{
				"number": 78, "title": "Demo <script>", "state": "OPEN", "isDraft": false,
				"baseRefName": "develop", "headRefName": "feature/demo",
				"url": "https://github.com/acme/widgets/pull/78", "reviewDecision": "APPROVED",
				"mergedAt": nil, "updatedAt": time.Now().UTC(), "isCrossRepository": false,
			})
		}
		conns["b"+strings.TrimPrefix(kv[0], "h")] = map[string]any{"nodes": nodes}
	}
	out, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": conns}})
	return out, nil, nil
}

// setupGitHubServer builds a server whose only workspace is a throwaway git repo (origin pointing
// to a fictitious github.com repo) with a worktree on feature/demo. gh is faked.
func setupGitHubServer(t *testing.T) (*Server, http.Handler, *fakeGitHubCLI) {
	t.Helper()
	dir, err := os.MkdirTemp("", "orbit-github-test-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "init.defaultBranch=main"}, args...)
		cmd := exec.Command("git", full...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git is needed for this test: %v %s", err, out)
		}
	}
	git("init")
	git("checkout", "-B", "main")
	git("commit", "--allow-empty", "-m", "init")
	git("worktree", "add", "-b", "feature/demo", filepath.Join(dir, "wt-demo"))

	ws := fmt.Sprintf(`[{"id":"demo","name":"Demo","type":"demo","basePath":%q,"defaultBase":"main","repoUrl":"https://github.com/acme/widgets.git"}]`, repo)
	if err := os.WriteFile(filepath.Join(dir, "workspaces.json"), []byte(ws), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{Port: "8080", AuthToken: "test-secret-token", DataDir: dir}
	srv := NewServer(cfg, session.NewManager(1024, filepath.Join(dir, "sessions_state.json")), "1.0.0")
	fake := &fakeGitHubCLI{}
	srv.githubPoller = githubprs.NewPoller(githubprs.Options{
		Store:   srv.githubStore,
		Bubbles: srv.bubbleMgr,
		Config:  func() githubprs.Config { return githubPRsConfigFrom(srv.pluginMgr) },
		Runner:  fake,
		Notify:  func() { srv.events.publish(eventKindGitHub) },
		MinGap:  -1,
		Logf:    func(string, ...any) {},
	})
	t.Cleanup(srv.githubPoller.Stop)
	return srv, srv.Routes(), fake
}

func TestGitHubPRsEndpoints(t *testing.T) {
	srv, h, fake := setupGitHubServer(t)
	const bubbleID = "demo-wt-demo"
	if _, ok := srv.bubbleMgr.GetBubble(bubbleID); !ok {
		t.Fatalf("worktree bubble %s not discovered: %v", bubbleID, srv.bubbleMgr.ListBubbles())
	}

	// Off by default: empty report, refresh refused, gh never called.
	code, out := clickupCall(t, h, "GET", "/api/github/prs", "")
	if code != http.StatusOK || out["enabled"] != false || len(out["bubbles"].(map[string]any)) != 0 {
		t.Fatalf("disabled report = %d %v", code, out)
	}
	if code, _ := clickupCall(t, h, "POST", "/api/github/prs/refresh", ""); code != http.StatusConflict {
		t.Fatalf("refresh while disabled = %d, want 409", code)
	}
	if fake.calls != 0 {
		t.Fatalf("gh called while disabled")
	}

	if code, _ := clickupCall(t, h, "POST", "/api/plugins/github_prs/toggle", `{"enabled": true}`); code != http.StatusOK {
		t.Fatalf("toggle = %d", code)
	}
	hints := srv.events.subscribe()
	defer srv.events.unsubscribe(hints)

	code, out = clickupCall(t, h, "POST", "/api/github/prs/refresh", "")
	if code != http.StatusOK {
		t.Fatalf("refresh = %d %v", code, out)
	}
	result := out["result"].(map[string]any)
	if result["repos"] != float64(1) || result["bubbles"] != float64(1) || result["withPrs"] != float64(1) || fake.calls != 1 {
		t.Fatalf("refresh result = %v (gh calls %d)", result, fake.calls)
	}
	if changes, _ := result["statusChanges"].([]any); len(changes) != 1 {
		t.Fatalf("status changes = %v", result["statusChanges"])
	}
	if b, _ := srv.bubbleMgr.GetBubble(bubbleID); b.TaskStatus != "pr_open" {
		t.Fatalf("bubble status = %q, want pr_open", b.TaskStatus)
	}
	got := strings.Join(drain(hints, 300*time.Millisecond), ",")
	if !strings.Contains(got, `{"type":"github"}`) || !strings.Contains(got, `{"type":"bubbles"}`) {
		t.Errorf("hints after refresh = %q, want github and bubbles", got)
	}

	code, out = clickupCall(t, h, "GET", "/api/github/prs", "")
	if code != http.StatusOK || out["enabled"] != true || out["autoStatus"] != true || out["lastPollAt"] == nil {
		t.Fatalf("report = %d %v", code, out)
	}
	bubbles := out["bubbles"].(map[string]any)
	entry, ok := bubbles[bubbleID].(map[string]any)
	if !ok || len(bubbles) != 1 || entry["branch"] != "feature/demo" || entry["repo"] != "acme/widgets" {
		t.Fatalf("bubbles = %v", bubbles)
	}
	pr := entry["prs"].([]any)[0].(map[string]any)
	if pr["number"] != float64(78) || pr["state"] != "OPEN" || pr["reviewDecision"] != "APPROVED" || pr["title"] != "Demo <script>" {
		t.Fatalf("pr = %v", pr)
	}
	if _, err := os.Stat(filepath.Join(srv.cfg.DataDir, githubPRsStoreFile)); err != nil {
		t.Errorf("store file not written: %v", err)
	}

	// Turning the plugin off hides the badges without losing the cache.
	if code, _ := clickupCall(t, h, "POST", "/api/plugins/github_prs/toggle", `{"enabled": false}`); code != http.StatusOK {
		t.Fatalf("toggle off = %d", code)
	}
	if _, out = clickupCall(t, h, "GET", "/api/github/prs", ""); len(out["bubbles"].(map[string]any)) != 0 {
		t.Errorf("disabled plugin still reports PRs: %v", out)
	}

	for _, c := range []struct{ method, path string }{{"GET", "/api/github/prs"}, {"POST", "/api/github/prs/refresh"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without token = %d, want 401", c.method, c.path, w.Code)
		}
	}
}

func TestGitHubPRsConfigFromPlugin(t *testing.T) {
	srv, h, _ := setupGitHubServer(t)
	cfg := githubPRsConfigFrom(srv.pluginMgr)
	if cfg.Enabled || cfg.Interval != githubprs.DefaultInterval || !cfg.AutoStatus {
		t.Fatalf("defaults = %+v", cfg)
	}
	if code, _ := clickupCall(t, h, "POST", "/api/plugins/github_prs/config", `{"config": {"interval_minutes": 1, "auto_status": false}}`); code != http.StatusOK {
		t.Fatalf("save config = %d", code)
	}
	cfg = githubPRsConfigFrom(srv.pluginMgr)
	if cfg.Interval != githubprs.MinInterval || cfg.AutoStatus {
		t.Fatalf("saved config = %+v (interval must clamp to the minimum)", cfg)
	}
}

func TestGitHubPRsRefreshAnswers202WhileThePollRuns(t *testing.T) {
	_, h, fake := setupGitHubServer(t)
	if code, _ := clickupCall(t, h, "POST", "/api/plugins/github_prs/toggle", `{"enabled": true}`); code != http.StatusOK {
		t.Fatalf("toggle = %d", code)
	}
	fake.block = make(chan struct{})
	defer close(fake.block)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest("POST", "/api/github/prs/refresh", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer test-secret-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != http.StatusAccepted || !strings.Contains(fmt.Sprint(out["message"]), "sigue en curso") || out["error"] != nil {
		t.Fatalf("refresh while the poll runs = %d %v, want 202 with a message", w.Code, out)
	}
}
