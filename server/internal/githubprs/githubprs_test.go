package githubprs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/bubble"
)

func TestParseRepoURL(t *testing.T) {
	ok := map[string]string{
		"https://github.com/acme/widgets.git":           "acme/widgets",
		"https://github.com/acme/widgets":               "acme/widgets",
		"https://github.com/acme/widgets/":              "acme/widgets",
		"http://github.com/acme/widgets.git":            "acme/widgets",
		"https://user:secret@github.com/acme/widgets":   "acme/widgets",
		"https://www.github.com/Acme/my.repo_name.git":  "Acme/my.repo_name",
		"git@github.com:acme/widgets.git":               "acme/widgets",
		"git@github.com:acme/widgets":                   "acme/widgets",
		"ssh://git@github.com/acme/widgets.git":         "acme/widgets",
		"ssh://git@ssh.github.com:443/acme/widgets.git": "acme/widgets",
		"git://github.com/acme/widgets.git":             "acme/widgets",
		"  https://GitHub.com/acme/widgets.git\n":       "acme/widgets",
	}
	for in, want := range ok {
		got, valid := ParseRepoURL(in)
		if !valid || got.String() != want {
			t.Errorf("ParseRepoURL(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, in := range []string{
		"",
		"https://gitlab.com/acme/widgets.git",
		"git@gitlab.com:acme/widgets.git",
		"https://github.example.com/acme/widgets.git",
		"https://github.com/acme",
		"https://github.com/acme/widgets/tree/main",
		`C:\repos\widgets`,
		"/home/user/widgets",
		"file:///home/user/widgets",
		"https://github.com/-bad/widgets",
		"https://github.com/acme/..",
		"https://github.com/acme/wid gets",
	} {
		if got, valid := ParseRepoURL(in); valid {
			t.Errorf("ParseRepoURL(%q) = %q, want not a GitHub repo", in, got)
		}
	}
}

func TestSkipBranch(t *testing.T) {
	for _, c := range []struct {
		branch, base string
		skip         bool
	}{
		{"feature/login", "develop", false},
		{"hotfix/fix-1", "main", false},
		{"bugfix/release-notes", "", false}, // only a release/ prefix counts
		{"main", "", true},
		{"master", "", true},
		{"develop", "", true},
		{"Development", "", true},
		{"production", "", true},
		{"release/1.2.0", "", true},
		{"staging", "staging", true}, // the workspace's own default base
		{"staging", "develop", false},
		{"", "", true},
		{"HEAD", "", true},
	} {
		if got := skipBranch(c.branch, c.base); got != c.skip {
			t.Errorf("skipBranch(%q, %q) = %v, want %v", c.branch, c.base, got, c.skip)
		}
	}
}

func TestGraphQLArgsAndParse(t *testing.T) {
	repo := Repo{Owner: "acme", Name: "widgets"}
	branches := []string{"feature/a", "feature/b=odd"}
	args := graphqlArgs(repo, branches)
	if args[0] != "api" || args[1] != "graphql" {
		t.Fatalf("args = %v", args)
	}
	vars := argVars(args)
	if vars["owner"] != "acme" || vars["name"] != "widgets" || vars["h0"] != "feature/a" || vars["h1"] != "feature/b=odd" {
		t.Fatalf("vars = %v", vars)
	}
	q := vars["query"]
	if strings.Contains(q, "feature/") || !strings.Contains(q, "b1:pullRequests(headRefName:$h1") {
		t.Fatalf("branch names must travel as variables, query = %s", q)
	}

	merged := "2026-01-02T10:00:00Z"
	body := fmt.Sprintf(`{"data":{"repository":{
		"b0":{"nodes":[
			{"number":40,"title":"A <b>","state":"OPEN","isDraft":true,"baseRefName":"develop","headRefName":"feature/a","url":"https://github.com/acme/widgets/pull/40","reviewDecision":"APPROVED","mergedAt":null,"updatedAt":"2026-01-03T00:00:00Z","isCrossRepository":false},
			{"number":39,"title":"fork","state":"OPEN","isDraft":false,"baseRefName":"develop","headRefName":"feature/a","url":"https://github.com/acme/widgets/pull/39","reviewDecision":null,"mergedAt":null,"updatedAt":"2026-01-01T00:00:00Z","isCrossRepository":true}
		]},
		"b1":{"nodes":[
			{"number":12,"title":"B","state":"MERGED","isDraft":false,"baseRefName":"main","headRefName":"feature/b=odd","url":"javascript:alert(1)","reviewDecision":null,"mergedAt":%q,"updatedAt":"2026-01-02T10:00:00Z","isCrossRepository":false}
		]}}}}`, merged)
	got, err := parseGraphQL(repo, branches, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	a := got["feature/a"]
	if len(a) != 1 || a[0].Number != 40 || !a[0].IsDraft || a[0].ReviewDecision != "APPROVED" || a[0].BaseRef != "develop" || a[0].Title != "A <b>" {
		t.Fatalf("feature/a = %+v (the fork PR must be dropped)", a)
	}
	b := got["feature/b=odd"]
	if len(b) != 1 || b[0].State != StateMerged || b[0].MergedAt == nil || b[0].URL != "" {
		t.Fatalf("feature/b = %+v (a non-GitHub URL must be dropped)", b)
	}

	if _, err := parseGraphQL(repo, branches, []byte(`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a Repository with the name 'acme/widgets'."}]}`)); err == nil || !strings.Contains(err.Error(), "sin acceso") {
		t.Fatalf("not found error = %v", err)
	}
	if _, err := parseGraphQL(repo, branches, []byte(`not json`)); err == nil {
		t.Fatal("garbage must fail")
	}
}

func TestClassifyRunError(t *testing.T) {
	repo := Repo{Owner: "acme", Name: "widgets"}
	generic := errors.New("exit status 1")
	cases := []struct {
		stdout, stderr string
		err            error
		want           error
		contains       string
	}{
		{"", "", ErrGHMissing, ErrGHMissing, ""},
		{"", "To get started with GitHub CLI, please run:  gh auth login\n", generic, ErrNotAuthenticated, ""},
		{"", "gh: HTTP 401: Bad credentials (https://api.github.com/graphql)", generic, ErrNotAuthenticated, ""},
		{"", "gh: API rate limit exceeded for user ID 1.", generic, ErrRateLimited, ""},
		{`{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`, "gh: API rate limit", generic, ErrRateLimited, ""},
		{`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a Repository"}]}`, "gh: Could not resolve", generic, nil, "sin acceso al repositorio acme/widgets"},
		{`{"errors":[{"type":"FORBIDDEN","message":"Resource protected by organization SAML enforcement."}]}`, "", generic, nil, "negó el acceso"},
		{"", "gh: something odd\nmore", generic, nil, "something odd"},
		{"", "", context.Canceled, context.Canceled, ""},
	}
	for _, c := range cases {
		got := classifyRunError(repo, []byte(c.stdout), []byte(c.stderr), c.err)
		if c.want != nil && !errors.Is(got, c.want) {
			t.Errorf("classify(%q, %q, %v) = %v, want %v", c.stdout, c.stderr, c.err, got, c.want)
		}
		if c.contains != "" && (got == nil || !strings.Contains(got.Error(), c.contains)) {
			t.Errorf("classify(%q, %q) = %v, want it to mention %q", c.stdout, c.stderr, got, c.contains)
		}
	}
	if !fatalError(ErrNotAuthenticated) || !fatalError(ErrGHMissing) || !fatalError(ErrRateLimited) || fatalError(errors.New("x")) {
		t.Error("fatalError classification is wrong")
	}
}

func TestNextStatus(t *testing.T) {
	open := func(n int) PR { return PR{Number: n, State: StateOpen} }
	merged := func(n int) PR { return PR{Number: n, State: StateMerged} }
	closed := func(n int) PR { return PR{Number: n, State: StateClosed} }
	cases := []struct {
		name    string
		current string
		prs     []PR
		want    string
		key     string
	}{
		{"no PRs", "in_progress", nil, "", ""},
		{"open from in_progress", "in_progress", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open from no status", "", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open from none", "none", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open from pending", "pending", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open from queued", "queued", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open from review", "review", []PR{open(78)}, StatusPROpen, "pr_open:#78"},
		{"open while already pr_open", StatusPROpen, []PR{open(78)}, "", ""},
		{"open on a done bubble", StatusDone, []PR{open(78)}, "", ""},
		{"open with an unknown status", "blocked", []PR{open(78)}, "", ""},
		{"merged from pr_open", StatusPROpen, []PR{merged(78)}, StatusDone, "done:#78"},
		// Only pr_open moves to done: a merged PR never closes a bubble still being worked on.
		{"merged while in_progress", "in_progress", []PR{merged(78)}, "", ""},
		{"merged with no status", "", []PR{merged(78)}, "", ""},
		{"merged while pending", "pending", []PR{merged(78)}, "", ""},
		{"merged while queued", "queued", []PR{merged(78)}, "", ""},
		{"merged while review", "review", []PR{merged(78)}, "", ""},
		{"hotfix: commits added after both PRs merged, bubble back in progress", "in_progress", []PR{merged(41), merged(40)}, "", ""},
		{"merged and closed while in_progress", "in_progress", []PR{merged(7), closed(6)}, "", ""},
		{"hotfix: one merged, one open", StatusPROpen, []PR{merged(41), open(40)}, "", ""},
		{"hotfix: one merged, one open, from review", "review", []PR{merged(41), open(40)}, StatusPROpen, "pr_open:#40"},
		{"hotfix: both merged", StatusPROpen, []PR{merged(41), merged(40)}, StatusDone, "done:#40,#41"},
		{"closed only", "in_progress", []PR{closed(5)}, "", ""},
		{"closed only, pr_open", StatusPROpen, []PR{closed(5), closed(6)}, "", ""},
		{"merged and closed: the closed attempt is ignored", StatusPROpen, []PR{merged(7), closed(6)}, StatusDone, "done:#7"},
		{"merged, closed and open: still waiting", StatusPROpen, []PR{merged(7), closed(6), open(8)}, "", ""},
		{"merged on done", StatusDone, []PR{merged(7)}, "", ""},
	}
	for _, c := range cases {
		got, key := nextStatus(c.current, c.prs)
		if got != c.want || key != c.key {
			t.Errorf("%s: nextStatus(%q) = %q, %q; want %q, %q", c.name, c.current, got, key, c.want, c.key)
		}
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "github_prs.json")

	s := OpenStore(path) // missing file: empty
	if r := s.Report(nil); len(r.Bubbles) != 0 || r.LastPollAt != nil {
		t.Fatalf("empty store report = %+v", r)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	mergedAt := at.Add(-time.Hour)
	st := storeState{
		LastPollAt: at,
		LastError:  "algo",
		Bubbles: map[string]BubblePRs{
			"ws-a": {Workspace: "ws", Repo: "acme/widgets", Branch: "feature/a", PRs: []PR{{Number: 1, Title: "T", State: StateMerged, MergedAt: &mergedAt, UpdatedAt: at}}},
			"ws-b": {Repo: "acme/widgets", Branch: "feature/b", PRs: []PR{{Number: 2, State: StateOpen}}},
		},
		AutoApplied: map[string]string{"ws-a": "done:#1"},
	}
	if err := s.replace(st); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary file left behind: %v", err)
	}

	again := OpenStore(path)
	r := again.Report(map[string]bool{"ws-a": true})
	if r.LastPollAt == nil || !r.LastPollAt.Equal(at) || r.LastError != "algo" || len(r.Bubbles) != 1 {
		t.Fatalf("reloaded report = %+v", r)
	}
	if got := r.Bubbles["ws-a"]; got.Branch != "feature/a" || got.PRs[0].MergedAt == nil || !got.PRs[0].MergedAt.Equal(mergedAt) {
		t.Fatalf("reloaded bubble = %+v", got)
	}
	if again.snapshot().AutoApplied["ws-a"] != "done:#1" {
		t.Error("auto-applied keys must survive a reload")
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"version": 1`) {
		t.Errorf("store must be versioned: %s", raw)
	}

	// A corrupt or newer file is a cache miss, not a crash.
	if err := os.WriteFile(path, []byte("{nope"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := OpenStore(path).Report(nil); len(r.Bubbles) != 0 {
		t.Errorf("corrupt store should start empty: %+v", r)
	}
	if err := os.WriteFile(path, []byte(`{"version": 99, "bubbles": {"x": {"repo": "a/b"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if r := OpenStore(path).Report(nil); len(r.Bubbles) != 0 {
		t.Errorf("newer store should start empty: %+v", r)
	}
}

// --- poller ---

// fakeBubbles is an in-memory bubble.Manager.
type fakeBubbles struct {
	mu         sync.Mutex
	bubbles    []bubble.Bubble
	workspaces []bubble.WorkspaceInfo
}

func (f *fakeBubbles) SnapshotBubbles() []bubble.Bubble {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bubble.Bubble(nil), f.bubbles...)
}

func (f *fakeBubbles) ListWorkspaces() []bubble.WorkspaceInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bubble.WorkspaceInfo(nil), f.workspaces...)
}

func (f *fakeBubbles) UpdateBubbleMetadata(id string, _ *string, _ *int, taskStatus *string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.bubbles {
		if f.bubbles[i].ID == id {
			if taskStatus != nil {
				f.bubbles[i].TaskStatus = *taskStatus
			}
			return nil
		}
	}
	return fmt.Errorf("bubble %s not found", id)
}

func (f *fakeBubbles) status(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.bubbles {
		if b.ID == id {
			return b.TaskStatus
		}
	}
	return "?"
}

func (f *fakeBubbles) setStatus(id, s string) { _ = f.UpdateBubbleMetadata(id, nil, nil, &s) }

func (f *fakeBubbles) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.bubbles {
		if f.bubbles[i].ID == id {
			f.bubbles = append(f.bubbles[:i], f.bubbles[i+1:]...)
			return
		}
	}
}

type fakeFailure struct {
	stdout, stderr string
	err            error
}

// fakeGH answers the GraphQL query of graphqlArgs from a table of PRs per repo and branch.
type fakeGH struct {
	mu      sync.Mutex
	calls   []map[string]string // the -f variables of each call
	prs     map[string]map[string][]PR
	failure map[string]fakeFailure // per repo "owner/name"
	block   chan struct{}          // when set, every call waits for it
}

func newFakeGH() *fakeGH {
	return &fakeGH{prs: map[string]map[string][]PR{}, failure: map[string]fakeFailure{}}
}

func (f *fakeGH) set(repo, branch string, prs ...PR) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.prs[repo] == nil {
		f.prs[repo] = map[string][]PR{}
	}
	f.prs[repo][branch] = prs
}

func (f *fakeGH) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeGH) Run(ctx context.Context, args []string) ([]byte, []byte, error) {
	vars := argVars(args)
	f.mu.Lock()
	f.calls = append(f.calls, vars)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	repo := vars["owner"] + "/" + vars["name"]
	if fail, ok := f.failure[repo]; ok {
		return []byte(fail.stdout), []byte(fail.stderr), fail.err
	}
	conns := map[string]any{}
	for i := 0; ; i++ {
		branch, ok := vars[fmt.Sprintf("h%d", i)]
		if !ok {
			break
		}
		nodes := []map[string]any{}
		for _, pr := range f.prs[repo][branch] {
			var review any
			if pr.ReviewDecision != "" {
				review = pr.ReviewDecision
			}
			nodes = append(nodes, map[string]any{
				"number": pr.Number, "title": pr.Title, "state": pr.State, "isDraft": pr.IsDraft,
				"baseRefName": pr.BaseRef, "headRefName": branch,
				"url":            fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number),
				"reviewDecision": review, "mergedAt": pr.MergedAt, "updatedAt": time.Now().UTC(),
				"isCrossRepository": false,
			})
		}
		conns[fmt.Sprintf("b%d", i)] = map[string]any{"nodes": nodes}
	}
	out, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": conns}})
	return out, nil, nil
}

// argVars returns the -f key=value pairs of a gh command line.
func argVars(args []string) map[string]string {
	vars := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-f" {
			kv := args[i+1]
			if eq := strings.Index(kv, "="); eq > 0 {
				vars[kv[:eq]] = kv[eq+1:]
			}
			i++
		}
	}
	return vars
}

type pollerFixture struct {
	p       *Poller
	gh      *fakeGH
	bubbles *fakeBubbles
	store   *Store
	cfg     *Config
	notify  *int
	logs    *[]string
	mu      *sync.Mutex
}

func newFixture(t *testing.T) pollerFixture {
	t.Helper()
	gh := newFakeGH()
	bubbles := &fakeBubbles{
		workspaces: []bubble.WorkspaceInfo{
			{ID: "app", Type: "app", RepoURL: "git@github.com:acme/widgets.git", DefaultBase: "staging"},
			{ID: "app2", Type: "app2", RepoURL: "https://github.com/acme/widgets"}, // same repo: one call
			{ID: "lab", Type: "lab", RepoURL: "https://gitlab.com/acme/other.git"},
			{ID: "local", Type: "local"},
		},
		bubbles: []bubble.Bubble{
			{ID: "app-root", Name: "App", Workspace: "app", Branch: "main"},
			{ID: "app-staging", Name: "Staging", Workspace: "app", Branch: "staging", IsWorktree: true},
			{ID: "app-release", Name: "Release", Workspace: "app", Branch: "release/2.0", IsWorktree: true},
			{ID: "app-feat", Name: "Feat", Workspace: "app", Branch: "feature/a", TaskStatus: "in_progress", IsWorktree: true},
			{ID: "app-hotfix", Name: "Hotfix", Workspace: "app", Branch: "hotfix/b", TaskStatus: "review", IsWorktree: true},
			{ID: "app-closed", Name: "Closed", Workspace: "app", Branch: "feature/c", TaskStatus: "in_progress", IsWorktree: true},
			{ID: "app-done", Name: "Done", Workspace: "app", Branch: "feature/d", TaskStatus: "done", IsWorktree: true},
			{ID: "app2-x", Name: "X", Workspace: "app2", Branch: "feature/x", IsWorktree: true},
			{ID: "lab-y", Name: "Y", Workspace: "lab", Branch: "feature/y", IsWorktree: true},
			{ID: "local-z", Name: "Z", Workspace: "local", Branch: "feature/z", IsWorktree: true},
		},
	}
	store := OpenStore(filepath.Join(t.TempDir(), "github_prs.json"))
	cfg := &Config{Enabled: true, Interval: DefaultInterval, AutoStatus: true}
	var mu sync.Mutex
	notify := 0
	var logs []string
	p := NewPoller(Options{
		Store:   store,
		Bubbles: bubbles,
		Config: func() Config {
			mu.Lock()
			defer mu.Unlock()
			return *cfg
		},
		Runner: gh,
		Notify: func() { mu.Lock(); notify++; mu.Unlock() },
		MinGap: -1,
		Logf: func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		},
	})
	t.Cleanup(p.Stop)
	return pollerFixture{p: p, gh: gh, bubbles: bubbles, store: store, cfg: cfg, notify: &notify, logs: &logs, mu: &mu}
}

func (f pollerFixture) setConfig(change func(c *Config)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.cfg)
}

func (f pollerFixture) logCount(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, l := range *f.logs {
		if strings.Contains(l, substr) {
			n++
		}
	}
	return n
}

func TestPollerFindsPRsAndMovesStatuses(t *testing.T) {
	f := newFixture(t)
	repo := "acme/widgets"
	f.gh.set(repo, "feature/a", PR{Number: 78, Title: "Feature A", State: StateOpen, BaseRef: "develop"})
	f.gh.set(repo, "hotfix/b", PR{Number: 41, State: StateOpen, BaseRef: "development"}, PR{Number: 40, State: StateMerged, BaseRef: "production"})
	f.gh.set(repo, "feature/c", PR{Number: 5, State: StateClosed})
	f.gh.set(repo, "feature/d", PR{Number: 6, State: StateOpen})
	f.gh.set(repo, "main", PR{Number: 1, State: StateOpen}) // never asked: base branch

	res, err := f.p.Poll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if f.gh.callCount() != 1 {
		t.Fatalf("want one gh call for the shared repo, got %d", f.gh.callCount())
	}
	asked := f.gh.calls[0]
	for _, skipped := range []string{"main", "staging", "release/2.0", "feature/y", "feature/z"} {
		for k, v := range asked {
			if strings.HasPrefix(k, "h") && v == skipped {
				t.Errorf("branch %q must not be looked up", skipped)
			}
		}
	}
	if res.Repos != 1 || res.Bubbles != 5 || res.WithPRs != 4 {
		t.Errorf("result = %+v", res)
	}

	want := map[string]string{
		"app-feat":   StatusPROpen,  // open PR
		"app-hotfix": StatusPROpen,  // one of two still open
		"app-closed": "in_progress", // closed without merge: untouched
		"app-done":   StatusDone,    // done never moves
		"app2-x":     "",            // no PRs
	}
	for id, s := range want {
		if got := f.bubbles.status(id); got != s {
			t.Errorf("%s status = %q, want %q", id, got, s)
		}
	}
	if len(res.StatusChanges) != 2 || f.logCount("estado") != 2 {
		t.Errorf("status changes = %+v, logs = %v", res.StatusChanges, *f.logs)
	}

	rep := f.store.Report(nil)
	if len(rep.Bubbles) != 4 || rep.Bubbles["app-feat"].PRs[0].Number != 78 || rep.Bubbles["app-feat"].Repo != repo || rep.LastPollAt == nil {
		t.Fatalf("report = %+v", rep)
	}
	if *f.notify != 1 {
		t.Errorf("notify = %d, want 1", *f.notify)
	}

	// Both hotfix PRs merged: done. Feature A merged too. Bubble X (no status, never pr_open) gets
	// a merged PR: it is not closed.
	f.gh.set(repo, "hotfix/b", PR{Number: 41, State: StateMerged}, PR{Number: 40, State: StateMerged})
	f.gh.set(repo, "feature/a", PR{Number: 78, State: StateMerged})
	f.gh.set(repo, "feature/x", PR{Number: 90, State: StateMerged})
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.bubbles.status("app-hotfix") != StatusDone || f.bubbles.status("app-feat") != StatusDone {
		t.Fatalf("hotfix = %q, feat = %q; want both done", f.bubbles.status("app-hotfix"), f.bubbles.status("app-feat"))
	}
	if got := f.bubbles.status("app2-x"); got != "" {
		t.Fatalf("a merged PR moved a bubble that was never pr_open: %q", got)
	}

	// Work added to the hotfix after its PRs merged: back in progress, the merged PRs leave it alone.
	f.bubbles.setStatus("app-hotfix", "in_progress")
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.bubbles.status("app-hotfix"); got != "in_progress" {
		t.Fatalf("reopened hotfix moved to %q", got)
	}

	// A bubble that is deleted is pruned from the store.
	f.bubbles.remove("app-closed")
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.store.Report(nil).Bubbles["app-closed"]; ok {
		t.Error("deleted bubble still in the store")
	}
	if _, ok := f.store.snapshot().AutoApplied["app-closed"]; ok {
		t.Error("deleted bubble still in the auto-applied memory")
	}
}

func TestPollerRespectsManualStatusAndAutoStatusOff(t *testing.T) {
	f := newFixture(t)
	f.gh.set("acme/widgets", "feature/a", PR{Number: 78, State: StateOpen})
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.bubbles.status("app-feat") != StatusPROpen {
		t.Fatalf("status = %q", f.bubbles.status("app-feat"))
	}

	// The user moves it back by hand: the same PR does not move it again.
	f.bubbles.setStatus("app-feat", "in_progress")
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.bubbles.status("app-feat"); got != "in_progress" {
		t.Fatalf("manual status overwritten: %q", got)
	}

	// A new PR is a new event.
	f.gh.set("acme/widgets", "feature/a", PR{Number: 79, State: StateOpen}, PR{Number: 78, State: StateOpen})
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.bubbles.status("app-feat"); got != StatusPROpen {
		t.Fatalf("new PR should move it again: %q", got)
	}

	// With auto status off nothing moves, but PRs are still stored.
	f.setConfig(func(c *Config) { c.AutoStatus = false })
	f.gh.set("acme/widgets", "feature/a", PR{Number: 79, State: StateMerged})
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.bubbles.status("app-feat"); got != StatusPROpen {
		t.Fatalf("auto status off still moved it: %q", got)
	}
	if prs := f.store.Report(nil).Bubbles["app-feat"].PRs; len(prs) != 1 || prs[0].State != StateMerged {
		t.Fatalf("stored PRs = %+v", prs)
	}
}

func TestPollerErrors(t *testing.T) {
	f := newFixture(t)
	f.gh.set("acme/widgets", "feature/a", PR{Number: 78, State: StateOpen})
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}

	// gh not authenticated: fatal, reported once, previous PRs kept.
	f.gh.failure["acme/widgets"] = fakeFailure{stderr: "To get started with GitHub CLI, please run:  gh auth login", err: errors.New("exit status 4")}
	for i := 0; i < 2; i++ {
		if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrNotAuthenticated) {
			t.Fatalf("poll %d err = %v", i, err)
		}
	}
	rep := f.store.Report(nil)
	if !strings.Contains(rep.LastError, "gh auth login") || len(rep.Bubbles["app-feat"].PRs) != 1 {
		t.Fatalf("report after auth error = %+v", rep)
	}
	if n := f.logCount("gh auth login"); n != 1 {
		t.Errorf("auth error logged %d times, want once", n)
	}

	// gh missing.
	f.gh.failure["acme/widgets"] = fakeFailure{err: ErrGHMissing}
	if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrGHMissing) {
		t.Fatalf("missing gh err = %v", err)
	}

	// No access to one repo: the poll goes on and reports it.
	f.bubbles.workspaces = append(f.bubbles.workspaces, bubble.WorkspaceInfo{ID: "priv", Type: "priv", RepoURL: "https://github.com/acme/private.git"})
	f.bubbles.bubbles = append(f.bubbles.bubbles, bubble.Bubble{ID: "priv-1", Name: "P", Workspace: "priv", Branch: "feature/p"})
	delete(f.gh.failure, "acme/widgets")
	f.gh.failure["acme/private"] = fakeFailure{
		stdout: `{"data":{"repository":null},"errors":[{"type":"NOT_FOUND","message":"Could not resolve to a Repository with the name 'acme/private'."}]}`,
		stderr: "gh: Could not resolve to a Repository", err: errors.New("exit status 1"),
	}
	res, err := f.p.Poll(context.Background())
	if err != nil {
		t.Fatalf("a per-repo error must not fail the poll: %v", err)
	}
	if res.Repos != 1 || len(res.Errors) != 1 || !strings.Contains(f.store.Report(nil).LastError, "acme/private") {
		t.Fatalf("result = %+v, lastError = %q", res, f.store.Report(nil).LastError)
	}

	// Recovered: the error clears.
	delete(f.gh.failure, "acme/private")
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := f.store.Report(nil).LastError; e != "" {
		t.Fatalf("lastError not cleared: %q", e)
	}
	if f.logCount("volvieron a funcionar") != 1 {
		t.Errorf("recovery not logged: %v", *f.logs)
	}

	// Rate limited: backs off without calling gh again.
	f.gh.failure["acme/private"] = fakeFailure{stderr: "gh: API rate limit exceeded for user", err: errors.New("exit status 1")}
	if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("rate limit err = %v", err)
	}
	before := f.gh.callCount()
	if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrRateLimited) || !strings.Contains(err.Error(), "se vuelve a intentar") {
		t.Fatalf("backoff err = %v", err)
	}
	if f.gh.callCount() != before {
		t.Error("gh was called during the backoff")
	}

	// Disabled plugin.
	f.setConfig(func(c *Config) { c.Enabled = false })
	if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled err = %v", err)
	}
}

func TestPollerSingleFlightAndStop(t *testing.T) {
	f := newFixture(t)
	f.gh.set("acme/widgets", "feature/a", PR{Number: 78, State: StateOpen})
	block := make(chan struct{})
	f.gh.mu.Lock()
	f.gh.block = block
	f.gh.mu.Unlock()

	var wg sync.WaitGroup
	results := make([]error, 3)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = f.p.Poll(context.Background())
		}(i)
	}
	for f.gh.callCount() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	// A caller that gives up does not cancel the shared poll (its wait also lets the others join).
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := f.p.Poll(ctx); !errors.Is(err, ErrStillRunning) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("impatient caller err = %v", err)
	}
	close(block)
	wg.Wait()
	for i, err := range results {
		if err != nil {
			t.Errorf("caller %d: %v", i, err)
		}
	}
	if n := f.gh.callCount(); n != 1 {
		t.Fatalf("concurrent polls ran gh %d times, want 1", n)
	}

	// Stop cancels a poll in flight and later polls are refused.
	f.gh.mu.Lock()
	f.gh.block = make(chan struct{})
	f.gh.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := f.p.Poll(context.Background()); done <- err }()
	for f.gh.callCount() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	f.p.Stop()
	if err := <-done; err == nil {
		t.Fatal("a stopped poll must fail")
	}
	if _, err := f.p.Poll(context.Background()); !errors.Is(err, ErrStopped) {
		t.Fatalf("poll after stop = %v", err)
	}
}

func TestPollerMinGapBetweenCalls(t *testing.T) {
	gh := newFakeGH()
	bubbles := &fakeBubbles{
		workspaces: []bubble.WorkspaceInfo{
			{ID: "a", Type: "a", RepoURL: "https://github.com/acme/one"},
			{ID: "b", Type: "b", RepoURL: "https://github.com/acme/two"},
		},
		bubbles: []bubble.Bubble{
			{ID: "a-1", Workspace: "a", Branch: "feature/1"},
			{ID: "b-1", Workspace: "b", Branch: "feature/1"},
		},
	}
	var times []time.Time
	var mu sync.Mutex
	runner := runnerFunc(func(ctx context.Context, args []string) ([]byte, []byte, error) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		return gh.Run(ctx, args)
	})
	p := NewPoller(Options{
		Store:   OpenStore(filepath.Join(t.TempDir(), "s.json")),
		Bubbles: bubbles,
		Config:  func() Config { return Config{Enabled: true} },
		Runner:  runner,
		MinGap:  80 * time.Millisecond,
		Logf:    func(string, ...any) {},
	})
	defer p.Stop()
	if _, err := p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(times) != 2 || times[1].Sub(times[0]) < 70*time.Millisecond {
		t.Fatalf("calls at %v, want two at least ~80ms apart", times)
	}
}

type runnerFunc func(ctx context.Context, args []string) ([]byte, []byte, error)

func (f runnerFunc) Run(ctx context.Context, args []string) ([]byte, []byte, error) {
	return f(ctx, args)
}

// The real bubble.Manager is a BubbleSource: the poller reads value copies taken under its lock.
var _ BubbleSource = (*bubble.Manager)(nil)

func TestStoreKeepsStateInMemoryWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	s := OpenStore(filepath.Join(blocker, "github_prs.json")) // its parent is a file: every write fails
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := s.replace(storeState{LastPollAt: at, AutoApplied: map[string]string{"b": "pr_open:#1"}})
	if err == nil {
		t.Fatal("the write should fail")
	}
	if !s.LastPollAt().Equal(at) || s.snapshot().AutoApplied["b"] != "pr_open:#1" {
		t.Fatal("a failed write must not lose the in-memory state")
	}
}

func TestPollerSurvivesAFailingDisk(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	f.p.opts.Store = OpenStore(filepath.Join(blocker, "github_prs.json"))
	f.store = f.p.opts.Store
	f.gh.set("acme/widgets", "feature/a", PR{Number: 78, State: StateOpen})

	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatalf("a disk error must not fail the poll: %v", err)
	}
	if f.bubbles.status("app-feat") != StatusPROpen {
		t.Fatalf("status = %q", f.bubbles.status("app-feat"))
	}

	// The user moves it back; with the disk still failing the memory of the change survives.
	f.bubbles.setStatus("app-feat", "in_progress")
	if _, err := f.p.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.bubbles.status("app-feat"); got != "in_progress" {
		t.Fatalf("manual status overwritten after a failed write: %q", got)
	}
	if n := f.logCount("no se pudo guardar"); n != 1 {
		t.Errorf("disk error logged %d times, want once", n)
	}

	// LastPollAt stayed in memory, so the loop does not poll again before the interval.
	calls := f.gh.callCount()
	f.p.pollIfDue()
	if f.gh.callCount() != calls {
		t.Error("pollIfDue polled again right away after a failed write")
	}
}

func TestPollerPerCallTimeoutSkipsOnlyThatRepo(t *testing.T) {
	f := newFixture(t)
	f.bubbles.workspaces = append(f.bubbles.workspaces, bubble.WorkspaceInfo{ID: "slow", Type: "slow", RepoURL: "https://github.com/acme/slow.git"})
	f.bubbles.bubbles = append(f.bubbles.bubbles, bubble.Bubble{ID: "slow-1", Name: "S", Workspace: "slow", Branch: "feature/s"})
	// acme/slow sorts before acme/widgets: the timeout must not stop the next repo.
	f.gh.failure["acme/slow"] = fakeFailure{err: fmt.Errorf("gh no respondió en 45s: %w", context.DeadlineExceeded)}
	f.gh.set("acme/widgets", "feature/a", PR{Number: 78, State: StateOpen})

	res, err := f.p.Poll(context.Background())
	if err != nil {
		t.Fatalf("a per-call timeout must not abort the poll: %v", err)
	}
	if res.Repos != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0], "acme/slow") {
		t.Fatalf("result = %+v", res)
	}
	if prs := f.store.Report(nil).Bubbles["app-feat"].PRs; len(prs) != 1 {
		t.Fatalf("the other repo was not read: %+v", f.store.Report(nil))
	}
	if !strings.Contains(f.store.Report(nil).LastError, "acme/slow") {
		t.Errorf("lastError = %q", f.store.Report(nil).LastError)
	}
}

// TestPollerWithRealManagerUnderConcurrentUpdates runs polls against a real bubble.Manager while
// statuses change. It is meant for "go test -race": the poller must only read copies.
func TestPollerWithRealManagerUnderConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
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
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0755); err != nil {
		t.Fatal(err)
	}
	ws := fmt.Sprintf(`[{"id":"demo","name":"Demo","type":"demo","basePath":%q,"defaultBase":"main","repoUrl":"https://github.com/acme/widgets.git"}]`, repo)
	if err := os.WriteFile(filepath.Join(data, "workspaces.json"), []byte(ws), 0600); err != nil {
		t.Fatal(err)
	}
	mgr := bubble.NewManager(data)
	const id = "demo-wt-demo"
	if _, ok := mgr.GetBubble(id); !ok {
		t.Fatalf("bubble %s not discovered", id)
	}

	gh := newFakeGH()
	gh.set("acme/widgets", "feature/demo", PR{Number: 78, State: StateOpen})
	p := NewPoller(Options{
		Store:   OpenStore(filepath.Join(data, "github_prs.json")),
		Bubbles: mgr,
		Config:  func() Config { return Config{Enabled: true, AutoStatus: true} },
		Runner:  gh,
		MinGap:  -1,
		Logf:    func(string, ...any) {},
	})
	defer p.Stop()

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		statuses := []string{"in_progress", "queued", "review"}
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			s := statuses[i%len(statuses)]
			_ = mgr.UpdateBubbleMetadata(id, nil, nil, &s)
		}
	}()
	for i := 0; i < 20; i++ {
		if _, err := p.Poll(context.Background()); err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
	}
	close(stop)
	<-done
	if gh.callCount() != 20 {
		t.Fatalf("gh calls = %d, want 20", gh.callCount())
	}
}
