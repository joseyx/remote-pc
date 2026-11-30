package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"orbit/internal/bubble"
	"orbit/internal/githubprs"
	"orbit/internal/plugin"
)

const (
	githubPRsPluginID  = "github_prs"
	githubPRsStoreFile = "github_prs.json"
	githubRefreshWait  = 150 * time.Second
)

// newGitHubPRPoller wires the GitHub PR poller to the plugin config, the bubbles and the event hub.
func newGitHubPRPoller(dataDir string, pluginMgr *plugin.Manager, bubbles *bubble.Manager, events *eventHub) (*githubprs.Store, *githubprs.Poller) {
	store := githubprs.OpenStore(filepath.Join(dataDir, githubPRsStoreFile))
	poller := githubprs.NewPoller(githubprs.Options{
		Store:   store,
		Bubbles: bubbles,
		Config:  func() githubprs.Config { return githubPRsConfigFrom(pluginMgr) },
		Notify:  func() { events.publish(eventKindGitHub) },
	})
	return store, poller
}

// githubPRsConfigFrom reads the plugin settings saved from Orbit > Plugins.
func githubPRsConfigFrom(pm *plugin.Manager) githubprs.Config {
	raw := pm.GetConfig(githubPRsPluginID)
	interval := githubprs.DefaultInterval
	if minutes := numberOf(raw["interval_minutes"]); minutes > 0 {
		interval = time.Duration(minutes * float64(time.Minute))
	}
	if interval < githubprs.MinInterval {
		interval = githubprs.MinInterval
	}
	autoStatus := true // default on; only an explicit false turns it off
	if v, ok := raw["auto_status"]; ok && v != nil {
		autoStatus = boolOf(v)
	}
	return githubprs.Config{
		Enabled:    pm.IsEnabled(githubPRsPluginID),
		Interval:   interval,
		AutoStatus: autoStatus,
	}
}

// githubPRsReport is the stored PRs of the bubbles that still exist. With the plugin off it is
// empty, so the dashboard shows no stale badges.
func (s *Server) githubPRsReport() githubprs.Report {
	cfg := githubPRsConfigFrom(s.pluginMgr)
	if !cfg.Enabled || s.githubStore == nil {
		return githubprs.Report{Enabled: cfg.Enabled, AutoStatus: cfg.AutoStatus, Bubbles: map[string]githubprs.BubblePRs{}}
	}
	keep := map[string]bool{}
	for _, b := range s.bubbleMgr.SnapshotBubbles() {
		keep[b.ID] = true
	}
	r := s.githubStore.Report(keep)
	r.Enabled, r.AutoStatus = cfg.Enabled, cfg.AutoStatus
	return r
}

// handleGitHubPRs lists the PRs found per bubble id, with the last poll time and error.
func (s *Server) handleGitHubPRs(w http.ResponseWriter, r *http.Request) {
	writeJSONStatus(w, http.StatusOK, s.githubPRsReport())
}

// handleGitHubPRsRefresh polls GitHub now and waits for it. Concurrent refreshes share one poll.
// If the caller stops waiting first, it answers 202: the poll goes on and its results arrive with
// the "github" hint.
func (s *Server) handleGitHubPRsRefresh(w http.ResponseWriter, r *http.Request) {
	if s.githubPoller == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"error": "la integración con GitHub no está disponible; revisa el log del daemon"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), githubRefreshWait)
	defer cancel()

	res, err := s.githubPoller.Poll(ctx)
	body := map[string]any{"result": res, "report": s.githubPRsReport()}
	switch {
	case errors.Is(err, githubprs.ErrStillRunning):
		body["message"] = "La revisión de PRs sigue en curso; los resultados llegarán en cuanto termine."
		writeJSONStatus(w, http.StatusAccepted, body)
	case errors.Is(err, githubprs.ErrDisabled):
		body["error"] = err.Error()
		writeJSONStatus(w, http.StatusConflict, body)
	case errors.Is(err, githubprs.ErrRateLimited):
		body["error"] = err.Error()
		writeJSONStatus(w, http.StatusTooManyRequests, body)
	case err != nil:
		body["error"] = err.Error()
		writeJSONStatus(w, http.StatusBadGateway, body)
	default:
		writeJSONStatus(w, http.StatusOK, body)
	}
}
