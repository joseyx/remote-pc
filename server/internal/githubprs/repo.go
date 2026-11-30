// Package githubprs finds the GitHub pull requests of each bubble's branch through the locally
// installed GitHub CLI (gh), keeps them in a small store and, optionally, moves the bubble's task
// status forward when a PR is opened or merged. It never stores a token: gh uses its own session.
package githubprs

import (
	"net/url"
	"regexp"
	"strings"
)

// Repo identifies a github.com repository.
type Repo struct {
	Owner string
	Name  string
}

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// key groups workspaces that point to the same repository (GitHub names are case-insensitive).
func (r Repo) key() string { return strings.ToLower(r.String()) }

var (
	// GitHub logins: alphanumerics and single hyphens, up to 39 characters.
	repoOwnerRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	repoNameRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// githubHosts are the hosts a github.com remote can use (ssh.github.com is SSH over port 443).
var githubHosts = map[string]bool{"github.com": true, "www.github.com": true, "ssh.github.com": true}

// ParseRepoURL extracts owner/name from a github.com remote URL. It accepts the https and http
// forms (with or without credentials), ssh://, git:// and the scp-like form git@github.com:o/r.git.
// Other hosts (GitHub Enterprise, GitLab...) and local paths return ok=false.
func ParseRepoURL(raw string) (Repo, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Repo{}, false
	}

	var host, path string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return Repo{}, false
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return Repo{}, false
		}
		host, path = u.Hostname(), u.Path
	} else {
		// scp-like syntax: [user@]host:owner/name(.git)
		colon := strings.Index(s, ":")
		if colon <= 0 {
			return Repo{}, false
		}
		before := s[:colon]
		if strings.ContainsAny(before, `/\`) {
			return Repo{}, false // a local path, not a host
		}
		if at := strings.LastIndex(before, "@"); at >= 0 {
			before = before[at+1:]
		}
		host, path = before, s[colon+1:]
	}

	if !githubHosts[strings.ToLower(host)] {
		return Repo{}, false
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	parts := strings.Split(path, "/")
	if len(parts) != 2 {
		return Repo{}, false
	}
	owner, name := parts[0], parts[1]
	if !repoOwnerRe.MatchString(owner) || !repoNameRe.MatchString(name) || name == "." || name == ".." {
		return Repo{}, false
	}
	return Repo{Owner: owner, Name: name}, true
}

// longLivedBranches never get PRs looked up: they are bases that receive PRs, not task branches.
var longLivedBranches = map[string]bool{
	"main":        true,
	"master":      true,
	"develop":     true,
	"development": true,
	"production":  true,
}

// skipBranch reports whether a bubble on branch must be left out: no branch (detached HEAD), the
// workspace's default base, a well-known long-lived branch or a release/* branch.
func skipBranch(branch, defaultBase string) bool {
	b := strings.ToLower(strings.TrimSpace(branch))
	if b == "" || b == "head" {
		return true
	}
	if longLivedBranches[b] || strings.HasPrefix(b, "release/") {
		return true
	}
	if base := strings.ToLower(strings.TrimSpace(defaultBase)); base != "" && b == base {
		return true
	}
	return false
}
