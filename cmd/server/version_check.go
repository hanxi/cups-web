package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// Official builds set both values with -ldflags.
var BuildChannel, BuildCommit string

const releasePage = "https://github.com/hanxi/cups-web/releases/tag/"

var (
	fullCommit    = regexp.MustCompile("^[0-9a-f]{40}$")
	releaseCommit = regexp.MustCompile("<!-- cups-web-commit=([0-9a-f]{40}) -->")
	stableTag     = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	githubUpdates = updateChecker{api: "https://api.github.com/repos/hanxi/cups-web", client: http.DefaultClient}
)

type updateResult struct {
	Channel       string `json:"channel"`
	Status        string `json:"status"`
	TargetVersion string `json:"targetVersion,omitempty"`
	ReleaseURL    string `json:"releaseUrl,omitempty"`
}

type updateChecker struct {
	api     string
	client  *http.Client
	mu      sync.Mutex
	expires time.Time
	result  updateResult
}

func versionCheckHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, githubUpdates.cached(Version, BuildChannel, BuildCommit))
}

// The running binary has one immutable build identity. Share its bounded check
// across sessions even if the initiating browser disconnects.
func (c *updateChecker) cached(version, channel, commit string) updateResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.result
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c.result = c.check(ctx, version, channel, commit)
	ttl := time.Hour
	if c.result.Status == "unknown" {
		ttl = 5 * time.Minute
	}
	c.expires = time.Now().Add(ttl)
	return c.result
}

func (c *updateChecker) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub returned %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out)
}

func (c *updateChecker) check(ctx context.Context, version, channel, commit string) updateResult {
	if channel == "" {
		channel = "dev"
		if stableTag.MatchString(version) && semver.IsValid(version) {
			channel = "stable"
		}
	}
	result := updateResult{Channel: channel, Status: "unknown"}
	var release struct {
		Tag  string `json:"tag_name"`
		Body string `json:"body"`
	}
	switch channel {
	case "stable":
		if !semver.IsValid(version) || c.get(ctx, "/releases/latest", &release) != nil || !semver.IsValid(release.Tag) {
			return result
		}
		if semver.Compare(release.Tag, version) <= 0 {
			result.Status = "current"
			return result
		}
		result.TargetVersion = release.Tag
	case "dev":
		if !fullCommit.MatchString(commit) || c.get(ctx, "/releases/tags/dev", &release) != nil || release.Tag != "dev" {
			return result
		}
		match := releaseCommit.FindStringSubmatch(release.Body)
		if match == nil {
			return result
		}
		if match[1] == commit {
			result.Status = "current"
			return result
		}
		var comparison struct{ Status string }
		// Later pages omit the potentially large changed-files list.
		if c.get(ctx, "/compare/"+commit+"..."+match[1]+"?page=2&per_page=1", &comparison) != nil {
			return result
		}
		switch comparison.Status {
		case "ahead":
			result.TargetVersion = "dev-" + match[1][:12]
		case "identical", "behind":
			result.Status = "current"
			return result
		default:
			return result
		}
	default:
		return result
	}
	result.Status = "available"
	result.ReleaseURL = releasePage + release.Tag
	return result
}
