package githubprs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"orbit/internal/bubble"
)

const (
	// DefaultInterval and MinInterval bound how often the daemon asks GitHub.
	DefaultInterval = 10 * time.Minute
	MinInterval     = 5 * time.Minute

	checkEvery      = time.Minute      // how often the loop re-reads the plugin config
	firstCheckDelay = 20 * time.Second // let the daemon finish starting before the first poll
	pollTimeout     = 3 * time.Minute

	// defaultMinGap is the minimum time between two gh calls, so a burst of manual refreshes or
	// many repositories never hammer the API.
	defaultMinGap = 2 * time.Second
	// rateLimitBackoff pauses polling after GitHub says the quota is exhausted.
	rateLimitBackoff = 15 * time.Minute
)

var (
	// ErrDisabled means the plugin is off.
	ErrDisabled = errors.New("el plugin «PRs de GitHub» no está habilitado: actívalo en Orbit > Plugins")
	// ErrStopped means the daemon is shutting down.
	ErrStopped = errors.New("la revisión de PRs de GitHub se detuvo")
	// ErrStillRunning means the caller stopped waiting while the poll goes on; its results arrive
	// with the "github" hint.
	ErrStillRunning = errors.New("la revisión de PRs sigue en curso")
)

// Config is the plugin configuration, read again before every check.
type Config struct {
	Enabled    bool
	Interval   time.Duration
	AutoStatus bool
}

// BubbleSource is the part of bubble.Manager the poller uses. SnapshotBubbles must return copies
// taken under the manager's lock: the poller reads them while statuses keep changing.
type BubbleSource interface {
	SnapshotBubbles() []bubble.Bubble
	ListWorkspaces() []bubble.WorkspaceInfo
	UpdateBubbleMetadata(id string, priority *string, customRank *int, taskStatus *string) error
}

// Options wires a Poller.
type Options struct {
	Store   *Store
	Bubbles BubbleSource
	Config  func() Config
	Runner  Runner // nil = the real gh
	// Notify is called after a poll that changed the stored PRs, the last error or a bubble status.
	// It must not block.
	Notify func()
	Now    func() time.Time
	// MinGap between gh calls: 0 = defaultMinGap, negative = none (tests).
	MinGap time.Duration
	Logf   func(format string, args ...any)
}

// StatusChange is an automatic move of a bubble's task status.
type StatusChange struct {
	BubbleID string `json:"bubbleId"`
	Name     string `json:"name"`
	From     string `json:"from"`
	To       string `json:"to"`
	Reason   string `json:"reason"` // the PRs behind it, e.g. "pr_open:#78"
}

// PollResult summarises one poll.
type PollResult struct {
	Repos         int            `json:"repos"`   // repositories queried successfully
	Bubbles       int            `json:"bubbles"` // bubbles whose branch was looked up
	WithPRs       int            `json:"withPrs"` // of those, the ones that have PRs
	StatusChanges []StatusChange `json:"statusChanges,omitempty"`
	Errors        []string       `json:"errors,omitempty"` // per-repository errors (the poll went on)
}

// Poller periodically looks up the PRs of every bubble's branch.
type Poller struct {
	opts   Options
	minGap time.Duration

	life   context.Context // cancelled by Stop; every poll runs under it
	cancel context.CancelFunc

	mu           sync.Mutex
	inflight     *pollCall
	started      bool
	stopped      bool
	lastCall     time.Time
	backoffUntil time.Time
	lastSaveErr  string // the last store write error logged, so a failing disk is logged once

	runs     sync.WaitGroup
	loopDone chan struct{}
}

// pollCall is the poll in flight; concurrent callers wait for the same one (single-flight).
type pollCall struct {
	done chan struct{}
	res  PollResult
	err  error
}

type bubbleRef struct {
	ID        string
	Name      string
	Workspace string
}

type repoTarget struct {
	repo     Repo
	branches map[string][]bubbleRef
}

// NewPoller builds a poller; Start launches its loop. Poll works without Start.
func NewPoller(o Options) *Poller {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Notify == nil {
		o.Notify = func() {}
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	if o.Runner == nil {
		o.Runner = NewExecRunner()
	}
	gap := o.MinGap
	switch {
	case gap == 0:
		gap = defaultMinGap
	case gap < 0:
		gap = 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Poller{opts: o, minGap: gap, life: ctx, cancel: cancel, loopDone: make(chan struct{})}
}

// Start launches the background loop. It is a no-op if already started or stopped.
func (p *Poller) Start() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.stopped {
		return
	}
	p.started = true
	go p.loop()
}

// Stop cancels the poll in flight, ends the loop and waits for both. It is idempotent.
func (p *Poller) Stop() {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return
	}
	p.stopped = true
	started := p.started
	p.mu.Unlock()

	p.cancel()
	if started {
		<-p.loopDone
	}
	p.runs.Wait()
}

func (p *Poller) loop() {
	defer close(p.loopDone)
	first := time.NewTimer(firstCheckDelay)
	defer first.Stop()
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-p.life.Done():
			return
		case <-first.C:
			p.pollIfDue()
		case <-tick.C:
			p.pollIfDue()
		}
	}
}

// pollIfDue polls when the plugin is on, the interval has elapsed and GitHub is not throttling.
// Errors are already logged by the poll (once per distinct error).
func (p *Poller) pollIfDue() {
	cfg := p.opts.Config()
	if !cfg.Enabled {
		return
	}
	interval := cfg.Interval
	if interval < MinInterval {
		interval = MinInterval
	}
	now := p.opts.Now()
	if last := p.opts.Store.LastPollAt(); !last.IsZero() && !last.After(now) && now.Sub(last) < interval {
		return
	}
	if p.inBackoff() {
		return
	}
	_, _ = p.Poll(p.life)
}

// Poll looks up the PRs now. A poll already in flight is joined instead of starting another. The
// poll runs under the poller's own context, so a caller that gives up (ctx) does not cancel it for
// the others; Stop does.
func (p *Poller) Poll(ctx context.Context) (PollResult, error) {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return PollResult{}, ErrStopped
	}
	c := p.inflight
	if c == nil {
		c = &pollCall{done: make(chan struct{})}
		p.inflight = c
		p.runs.Add(1)
		go p.run(c)
	}
	p.mu.Unlock()

	select {
	case <-c.done:
		return c.res, c.err
	case <-ctx.Done():
		return PollResult{}, fmt.Errorf("%w (%w)", ErrStillRunning, ctx.Err())
	}
}

func (p *Poller) run(c *pollCall) {
	defer p.runs.Done()
	ctx, cancel := context.WithTimeout(p.life, pollTimeout)
	defer cancel()
	res, err := p.poll(ctx)

	p.mu.Lock()
	p.inflight = nil
	p.mu.Unlock()
	c.res, c.err = res, err
	close(c.done)
}

func (p *Poller) inBackoff() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return time.Now().Before(p.backoffUntil)
}

func (p *Poller) poll(ctx context.Context) (PollResult, error) {
	var res PollResult
	cfg := p.opts.Config()
	if !cfg.Enabled {
		return res, ErrDisabled
	}
	p.mu.Lock()
	until := p.backoffUntil
	p.mu.Unlock()
	if time.Now().Before(until) {
		return res, fmt.Errorf("%w: se vuelve a intentar a las %s", ErrRateLimited, until.Local().Format("15:04"))
	}

	start := p.opts.Now()
	prev := p.opts.Store.snapshot()
	targets := collectTargets(p.opts.Bubbles.SnapshotBubbles(), p.opts.Bubbles.ListWorkspaces())

	next := storeState{
		Version:     storeVersion,
		LastPollAt:  start,
		Bubbles:     map[string]BubblePRs{},
		AutoApplied: prev.AutoApplied,
	}
	fresh := map[string]BubblePRs{} // bubbles looked up in this poll, with or without PRs
	var fatal error
	for _, t := range targets {
		if fatal == nil {
			found, err := p.fetchRepo(ctx, t)
			if err == nil {
				res.Repos++
				for branch, refs := range t.branches {
					prs := found[branch]
					for _, ref := range refs {
						entry := BubblePRs{Workspace: ref.Workspace, Repo: t.repo.String(), Branch: branch, PRs: prs}
						fresh[ref.ID] = entry
						res.Bubbles++
						if len(prs) > 0 {
							res.WithPRs++
							next.Bubbles[ref.ID] = entry
						}
					}
				}
				continue
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				// Shutting down or out of time: nothing is saved, the next poll starts over.
				return res, fmt.Errorf("la revisión de PRs no terminó: %w", ctxErr)
			}
			if fatalError(err) {
				fatal = err
			} else {
				res.Errors = append(res.Errors, err.Error())
			}
		}
		// This repository was not read: keep what the last poll found for its bubbles while they
		// stay on the same branch.
		for branch, refs := range t.branches {
			for _, ref := range refs {
				if old, ok := prev.Bubbles[ref.ID]; ok && old.Branch == branch {
					next.Bubbles[ref.ID] = old
				}
			}
		}
	}

	existing := p.applyStatuses(cfg, fresh, next.AutoApplied, &res)

	for id := range next.AutoApplied {
		if !existing[id] {
			delete(next.AutoApplied, id)
		}
	}
	switch {
	case fatal != nil:
		next.LastError = fatal.Error()
	case len(res.Errors) == 1:
		next.LastError = res.Errors[0]
	case len(res.Errors) > 1:
		next.LastError = fmt.Sprintf("%d repositorios con error; el primero: %s", len(res.Errors), res.Errors[0])
	}
	if errors.Is(fatal, ErrRateLimited) {
		p.mu.Lock()
		p.backoffUntil = time.Now().Add(rateLimitBackoff)
		p.mu.Unlock()
	}

	changed := prev.LastError != next.LastError || !sameBubbles(prev.Bubbles, next.Bubbles)
	// replace keeps the new state in memory even when the disk write fails, so LastPollAt and
	// AutoApplied still pace the polls and protect manual statuses until the disk recovers.
	p.logSaveError(p.opts.Store.replace(next))
	p.logErrorChange(prev.LastError, next.LastError)
	if changed || len(res.StatusChanges) > 0 {
		p.opts.Notify()
	}
	return res, fatal
}

// applyStatuses moves the status of the bubbles looked up in this poll when auto status is on,
// and returns the IDs of every bubble that still exists. Statuses are read again here, after the
// gh calls, so a change made meanwhile is not overwritten with a stale value.
func (p *Poller) applyStatuses(cfg Config, fresh map[string]BubblePRs, applied map[string]string, res *PollResult) map[string]bool {
	current := p.opts.Bubbles.SnapshotBubbles()
	existing := make(map[string]bool, len(current))
	type state struct{ name, status string }
	byID := make(map[string]state, len(current))
	for _, b := range current {
		existing[b.ID] = true
		byID[b.ID] = state{name: b.Name, status: b.TaskStatus}
	}
	if !cfg.AutoStatus {
		return existing
	}

	ids := make([]string, 0, len(fresh))
	for id := range fresh {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		b, ok := byID[id]
		if !ok {
			continue
		}
		target, key := nextStatus(b.status, fresh[id].PRs)
		if target == "" || applied[id] == key {
			continue // nothing to do, or already applied once for these PRs (the user may have changed it since)
		}
		to := target
		if err := p.opts.Bubbles.UpdateBubbleMetadata(id, nil, nil, &to); err != nil {
			p.opts.Logf("[github] no se pudo cambiar el estado de %s a %s: %v", id, target, err)
			continue
		}
		applied[id] = key
		from := b.status
		if from == "" {
			from = "sin estado"
		}
		p.opts.Logf("[github] %s (%s): estado %s → %s por sus PRs (%s)", b.name, id, from, target, strings.TrimPrefix(key, target+":"))
		res.StatusChanges = append(res.StatusChanges, StatusChange{BubbleID: id, Name: b.name, From: b.status, To: target, Reason: key})
	}
	return existing
}

// logSaveError logs a store write error once per distinct error, and when writes recover.
func (p *Poller) logSaveError(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	p.mu.Lock()
	before := p.lastSaveErr
	p.lastSaveErr = msg
	p.mu.Unlock()
	switch {
	case msg != "" && msg != before:
		p.opts.Logf("[github] no se pudo guardar el estado en disco (sigue en memoria): %v", err)
	case msg == "" && before != "":
		p.opts.Logf("[github] el estado se vuelve a guardar en disco")
	}
}

// logErrorChange logs an error once, when it first appears or changes, and when it clears.
func (p *Poller) logErrorChange(before, after string) {
	switch {
	case after != "" && after != before:
		p.opts.Logf("[github] %s", after)
	case after == "" && before != "":
		p.opts.Logf("[github] las consultas a GitHub volvieron a funcionar")
	}
}

// fetchRepo reads the PRs of every branch of t, in as few gh calls as possible.
func (p *Poller) fetchRepo(ctx context.Context, t *repoTarget) (map[string][]PR, error) {
	branches := sortedBranches(t.branches)
	out := make(map[string][]PR, len(branches))
	for start := 0; start < len(branches); start += branchesPerQuery {
		end := start + branchesPerQuery
		if end > len(branches) {
			end = len(branches)
		}
		chunk := branches[start:end]
		stdout, stderr, err := p.runGH(ctx, graphqlArgs(t.repo, chunk))
		if err != nil {
			return nil, classifyRunError(t.repo, stdout, stderr, err)
		}
		found, err := parseGraphQL(t.repo, chunk, stdout)
		if err != nil {
			return nil, err
		}
		for b, prs := range found {
			out[b] = prs
		}
	}
	return out, nil
}

// runGH runs gh, waiting first if the previous call was less than minGap ago.
func (p *Poller) runGH(ctx context.Context, args []string) ([]byte, []byte, error) {
	if p.minGap > 0 {
		p.mu.Lock()
		wait := p.minGap - time.Since(p.lastCall)
		p.mu.Unlock()
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return nil, nil, ctx.Err()
			}
		}
	}
	defer func() {
		p.mu.Lock()
		p.lastCall = time.Now()
		p.mu.Unlock()
	}()
	return p.opts.Runner.Run(ctx, args)
}

// collectTargets groups the bubbles to look up by GitHub repository (one gh call per repository,
// even when several workspaces share it). Bubbles of non-GitHub workspaces and bubbles on a base
// or long-lived branch are left out.
func collectTargets(bubbles []bubble.Bubble, workspaces []bubble.WorkspaceInfo) []*repoTarget {
	wsByType := make(map[bubble.WorkspaceType]bubble.WorkspaceInfo, len(workspaces))
	for _, ws := range workspaces {
		wsByType[ws.Type] = ws
	}
	byRepo := map[string]*repoTarget{}
	for _, b := range bubbles {
		ws, ok := wsByType[b.Workspace]
		if !ok {
			continue
		}
		repo, ok := ParseRepoURL(ws.RepoURL)
		if !ok {
			continue
		}
		branch := strings.TrimSpace(b.Branch)
		if skipBranch(branch, ws.DefaultBase) {
			continue
		}
		t := byRepo[repo.key()]
		if t == nil {
			t = &repoTarget{repo: repo, branches: map[string][]bubbleRef{}}
			byRepo[repo.key()] = t
		}
		t.branches[branch] = append(t.branches[branch], bubbleRef{ID: b.ID, Name: b.Name, Workspace: string(b.Workspace)})
	}
	keys := make([]string, 0, len(byRepo))
	for k := range byRepo {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*repoTarget, 0, len(keys))
	for _, k := range keys {
		out = append(out, byRepo[k])
	}
	return out
}

func sameBubbles(a, b map[string]BubblePRs) bool {
	if len(a) != len(b) {
		return false
	}
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}
