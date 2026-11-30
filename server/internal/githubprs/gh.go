package githubprs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// ghCallTimeout bounds one gh invocation.
	ghCallTimeout = 45 * time.Second
	// branchesPerQuery is how many branches go in one GraphQL query (one alias each). It keeps the
	// command line far below the Windows limit; repos with more bubbles take a few calls.
	branchesPerQuery = 30
	// prsPerBranch is how many PRs are read per branch, newest first. A task branch rarely has
	// more than two (a hotfix to production and to development).
	prsPerBranch = 10
	// maxGHOutput bounds what is kept of gh's stdout and stderr.
	maxGHOutput = 4 << 20
)

// Errors that stop a poll: every other repo would fail the same way.
var (
	ErrGHMissing        = errors.New("no se encontró GitHub CLI (gh): instálalo desde https://cli.github.com y ejecuta «gh auth login»")
	ErrNotAuthenticated = errors.New("gh no tiene una sesión de GitHub iniciada: ejecuta «gh auth login» en una terminal")
	ErrRateLimited      = errors.New("GitHub limitó las consultas (rate limit)")
)

// fatalError reports whether err must stop the poll instead of only skipping one repository. A gh
// call that timed out is not fatal: only that repository is skipped (the poll's own context
// ending is handled by the poller before this is asked).
func fatalError(err error) bool {
	return errors.Is(err, ErrGHMissing) || errors.Is(err, ErrNotAuthenticated) || errors.Is(err, ErrRateLimited)
}

// Runner runs the GitHub CLI with args (no shell involved) and returns its output.
type Runner interface {
	Run(ctx context.Context, args []string) (stdout, stderr []byte, err error)
}

// ExecRunner runs the gh binary found on PATH (or in its usual install folders).
type ExecRunner struct {
	Timeout time.Duration
}

// NewExecRunner returns the production runner.
func NewExecRunner() *ExecRunner { return &ExecRunner{Timeout: ghCallTimeout} }

// Run executes gh. A missing binary returns ErrGHMissing.
func (r *ExecRunner) Run(ctx context.Context, args []string) ([]byte, []byte, error) {
	path, err := findGH()
	if err != nil {
		return nil, nil, ErrGHMissing
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = ghCallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(),
		"GH_PROMPT_DISABLED=1",
		"GH_NO_UPDATE_NOTIFIER=1",
		"GH_SPINNER_DISABLED=1",
		"NO_COLOR=1",
	)
	hideWindow(cmd)
	stdout := &limitedBuffer{max: maxGHOutput}
	stderr := &limitedBuffer{max: maxGHOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err = cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil && err != nil {
		if errors.Is(ctxErr, context.DeadlineExceeded) {
			return stdout.Bytes(), stderr.Bytes(), fmt.Errorf("gh no respondió en %s: %w", timeout, ctxErr)
		}
		return stdout.Bytes(), stderr.Bytes(), ctxErr
	}
	var notFound *exec.Error
	if errors.As(err, &notFound) {
		return nil, nil, ErrGHMissing
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

// findGH looks gh up on PATH, then in the folders its Windows installers use (a daemon started at
// logon may not see the PATH of an interactive shell).
func findGH() (string, error) {
	if p, err := exec.LookPath("gh"); err == nil {
		return p, nil
	}
	if runtime.GOOS != "windows" {
		return "", ErrGHMissing
	}
	var candidates []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		if dir := os.Getenv(env); dir != "" {
			candidates = append(candidates, filepath.Join(dir, "GitHub CLI", "gh.exe"))
		}
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		candidates = append(candidates, filepath.Join(dir, "Programs", "GitHub CLI", "gh.exe"))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, nil
		}
	}
	return "", ErrGHMissing
}

// limitedBuffer keeps the first max bytes written and discards the rest.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			_, _ = b.Buffer.Write(p[:room])
		} else {
			_, _ = b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// prFields is what is read of each pull request.
const prFields = "number title state isDraft baseRefName headRefName url reviewDecision mergedAt updatedAt isCrossRepository"

// graphqlArgs builds the gh arguments for one query that reads the PRs of every branch at once:
// one aliased pullRequests(headRefName:) connection per branch. Branch names travel as GraphQL
// variables (-f, raw strings), never inside the query text.
func graphqlArgs(repo Repo, branches []string) []string {
	var q strings.Builder
	q.WriteString("query($owner:String!,$name:String!")
	for i := range branches {
		fmt.Fprintf(&q, ",$h%d:String!", i)
	}
	q.WriteString("){repository(owner:$owner,name:$name){")
	for i := range branches {
		fmt.Fprintf(&q, "b%d:pullRequests(headRefName:$h%d,first:%d,orderBy:{field:CREATED_AT,direction:DESC}){nodes{%s}}",
			i, i, prsPerBranch, prFields)
	}
	q.WriteString("}}")

	args := []string{"api", "graphql", "-f", "query=" + q.String(), "-f", "owner=" + repo.Owner, "-f", "name=" + repo.Name}
	for i, b := range branches {
		args = append(args, "-f", "h"+strconv.Itoa(i)+"="+b)
	}
	return args
}

type gqlPR struct {
	Number            int        `json:"number"`
	Title             string     `json:"title"`
	State             string     `json:"state"`
	IsDraft           bool       `json:"isDraft"`
	BaseRefName       string     `json:"baseRefName"`
	HeadRefName       string     `json:"headRefName"`
	URL               string     `json:"url"`
	ReviewDecision    *string    `json:"reviewDecision"`
	MergedAt          *time.Time `json:"mergedAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	IsCrossRepository bool       `json:"isCrossRepository"`
}

type gqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type gqlResponse struct {
	Data struct {
		Repository map[string]*struct {
			Nodes []gqlPR `json:"nodes"`
		} `json:"repository"`
	} `json:"data"`
	Errors []gqlError `json:"errors"`
}

// parseGraphQL maps the response of graphqlArgs back to branches. PRs opened from forks are
// dropped: a fork's branch may share the name but it is not the bubble's work.
func parseGraphQL(repo Repo, branches []string, stdout []byte) (map[string][]PR, error) {
	var resp gqlResponse
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return nil, fmt.Errorf("respuesta de gh ilegible para %s: %w", repo, err)
	}
	if len(resp.Errors) > 0 && resp.Data.Repository == nil {
		return nil, classifyGraphQLErrors(repo, resp.Errors)
	}
	if resp.Data.Repository == nil {
		return nil, fmt.Errorf("sin acceso al repositorio %s (o no existe)", repo)
	}
	out := make(map[string][]PR, len(branches))
	for i, branch := range branches {
		conn := resp.Data.Repository["b"+strconv.Itoa(i)]
		if conn == nil {
			continue
		}
		for _, n := range conn.Nodes {
			if n.IsCrossRepository || n.HeadRefName != branch {
				continue
			}
			out[branch] = append(out[branch], n.toPR())
		}
	}
	return out, nil
}

func (n gqlPR) toPR() PR {
	pr := PR{
		Number:    n.Number,
		Title:     n.Title,
		State:     strings.ToUpper(n.State),
		IsDraft:   n.IsDraft,
		BaseRef:   n.BaseRefName,
		MergedAt:  n.MergedAt,
		UpdatedAt: n.UpdatedAt,
	}
	if strings.HasPrefix(n.URL, "https://github.com/") {
		pr.URL = n.URL
	}
	if n.ReviewDecision != nil {
		pr.ReviewDecision = *n.ReviewDecision
	}
	return pr
}

func classifyGraphQLErrors(repo Repo, errs []gqlError) error {
	for _, e := range errs {
		msg := strings.ToLower(e.Message)
		switch {
		case e.Type == "RATE_LIMITED" || strings.Contains(msg, "rate limit"):
			return ErrRateLimited
		case e.Type == "NOT_FOUND" || strings.Contains(msg, "could not resolve to a repository"):
			return fmt.Errorf("sin acceso al repositorio %s (o no existe): revisa que la cuenta de «gh auth status» lo pueda ver", repo)
		case e.Type == "FORBIDDEN" || strings.Contains(msg, "saml") || strings.Contains(msg, "not accessible"):
			return fmt.Errorf("GitHub negó el acceso a %s: %s", repo, oneLine(e.Message))
		}
	}
	return fmt.Errorf("GitHub respondió con error para %s: %s", repo, oneLine(errs[0].Message))
}

// classifyRunError turns a failed gh invocation into a readable error. The GraphQL body, when gh
// printed one, is more precise than its stderr.
func classifyRunError(repo Repo, stdout, stderr []byte, runErr error) error {
	if errors.Is(runErr, ErrGHMissing) || errors.Is(runErr, context.Canceled) {
		return runErr
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", repo, runErr) // "acme/widgets: gh no respondió en 45s: ..."
	}
	text := strings.ToLower(string(stderr))
	var exitErr *exec.ExitError
	exitCode := -1
	if errors.As(runErr, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	switch {
	case exitCode == 4, strings.Contains(text, "gh auth login"), strings.Contains(text, "bad credentials"),
		strings.Contains(text, "http 401"), strings.Contains(text, "authentication required"):
		return ErrNotAuthenticated
	case strings.Contains(text, "rate limit"), strings.Contains(text, "abuse detection"):
		return ErrRateLimited
	}
	var resp gqlResponse
	if len(bytes.TrimSpace(stdout)) > 0 && json.Unmarshal(stdout, &resp) == nil && len(resp.Errors) > 0 {
		return classifyGraphQLErrors(repo, resp.Errors)
	}
	if msg := oneLine(string(stderr)); msg != "" {
		return fmt.Errorf("gh falló con %s: %s", repo, msg)
	}
	return fmt.Errorf("gh falló con %s: %v", repo, runErr)
}

// oneLine keeps the first non-empty line of s, without gh's "gh: " prefix, cut to 200 characters.
func oneLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "gh:"))
		if line == "" {
			continue
		}
		if r := []rune(line); len(r) > 200 {
			line = string(r[:200]) + "…"
		}
		return line
	}
	return ""
}

// sortedBranches returns the keys of m in a stable order (stable queries are easier to debug).
func sortedBranches(m map[string][]bubbleRef) []string {
	out := make([]string, 0, len(m))
	for b := range m {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}
