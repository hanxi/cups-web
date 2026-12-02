package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseUpdates(t *testing.T) {
	local, remote := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, tc := range []struct {
		name, version, channel, commit, tag, target, comparison, want string
	}{
		{"new stable", "v1.9.0", "", "", "v1.10.0", "", "", "available"},
		{"equal stable", "v1.9.0", "", "", "v1.9.0", "", "", "current"},
		{"older stable", "v2.0.0", "", "", "v1.10.0", "", "", "current"},
		{"invalid release", "v2.0.0", "", "", "dev", "", "", "unknown"},
		{"same commit", "dev", "", local, "dev", local, "", "current"},
		{"newer dev at tagged local commit", "v1.2.3", "dev", local, "dev", remote, "ahead", "available"},
		{"older dev", "v1.2.3-3-gaaaaaaa", "", local, "dev", remote, "behind", "current"},
		{"diverged dev", "dev", "", local, "dev", remote, "diverged", "unknown"},
		{"missing release metadata", "dev", "", local, "dev", "", "", "unknown"},
		{"missing local metadata", "dev", "", "", "dev", remote, "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/releases/latest":
					if tc.commit != "" {
						t.Error("dev build queried latest")
					}
					json.NewEncoder(w).Encode(map[string]string{"tag_name": tc.tag})
				case "/releases/tags/dev":
					json.NewEncoder(w).Encode(map[string]string{"tag_name": tc.tag, "body": "<!-- cups-web-commit=" + tc.target + " -->"})
				case "/compare/" + local + "..." + remote:
					if tc.comparison == "" {
						t.Error("unexpected compare")
					}
					json.NewEncoder(w).Encode(map[string]string{"status": tc.comparison})
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			c := updateChecker{api: srv.URL, client: srv.Client()}
			got := c.check(t.Context(), tc.version, tc.channel, tc.commit)
			if got.Status != tc.want {
				t.Fatalf("got %+v, want %s", got, tc.want)
			}
			if tc.want == "available" && (got.ReleaseURL != releasePage+tc.tag || got.TargetVersion == "") {
				t.Fatalf("invalid link or version: %+v", got)
			}
		})
	}
}

func TestReleaseUpdateCache(t *testing.T) {
	for _, code := range []int{200, 404, 403, 429} {
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(map[string]string{"tag_name": "v1.0.0"})
		}))
		c := updateChecker{api: srv.URL, client: srv.Client()}
		want, ttl := "current", time.Hour
		if code != 200 {
			want, ttl = "unknown", 5*time.Minute
		}
		var group sync.WaitGroup
		for range 8 {
			group.Go(func() {
				if got := c.cached("v1.0.0", "stable", ""); got.Status != want {
					t.Errorf("HTTP %d: %+v", code, got)
				}
			})
		}
		group.Wait()
		if requests.Load() != 1 || time.Until(c.expires) > ttl || time.Until(c.expires) < ttl-time.Minute {
			t.Errorf("HTTP %d: requests %d, TTL %v", code, requests.Load(), time.Until(c.expires))
		}
		c.expires = time.Time{}
		c.cached("v1.0.0", "stable", "")
		if requests.Load() != 2 {
			t.Error("expired cache did not refresh")
		}
		srv.Close()
	}
}
