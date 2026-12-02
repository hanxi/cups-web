package main

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cups-web/internal/store"
)

func setupOIDCResolutionStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "oidc.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	previousStore, previousConfig := appStore, oidcCfg
	appStore, oidcCfg = db, oidcConfig{AutoCreate: true, UsernameClaim: "preferred_username"}
	t.Cleanup(func() {
		appStore, oidcCfg = previousStore, previousConfig
		db.Close()
	})
	return db
}

func TestOIDCConcurrentUserResolution(t *testing.T) {
	db := setupOIDCResolutionStore(t)
	ctx := t.Context()
	const issuer = "https://issuer.example"
	// Simultaneous callbacks include both repeated identities and different
	// people who have the same display name.
	subjects := []string{"a", "b", "c", "d", "a", "b", "e", "a"}
	type result struct {
		subject string
		id      int64
		code    string
	}
	results := make(chan result, len(subjects))
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(len(subjects))
	for _, sub := range subjects {
		go func() {
			ready.Done()
			<-start
			user, code := resolveOIDCUser(ctx, issuer, oidcClaims{
				Subject: sub, Raw: map[string]any{"preferred_username": "shared-name"},
			})
			results <- result{sub, user.ID, code}
		}()
	}
	ready.Wait()
	close(start)
	ids := map[string]int64{}
	for range subjects {
		r := <-results
		if r.code != "" {
			t.Errorf("resolve %q: %s", r.subject, r.code)
			continue
		}
		if previous := ids[r.subject]; previous != 0 && previous != r.id {
			t.Errorf("subject %q bound to users %d and %d", r.subject, previous, r.id)
		}
		ids[r.subject] = r.id
	}
	for _, table := range []string{"users", "oidc_identities"} {
		var count int
		if err := db.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != 5 {
			t.Errorf("%s: got %d rows, want 5: %v", table, count, err)
		}
	}
	seen := map[int64]bool{}
	for sub, id := range ids {
		// Login after the provider renames this identity keeps its existing
		// local name and never joins another identity's account.
		user, code := resolveOIDCUser(ctx, issuer, oidcClaims{
			Subject: sub, Raw: map[string]any{"preferred_username": "changed"},
		})
		if code != "" || seen[id] || user.ID != id || !strings.HasPrefix(user.Username, "shared-name") {
			t.Errorf("subject %q: previous id=%d, current id=%d, name=%q, code=%q", sub, id, user.ID, user.Username, code)
		}
		seen[id] = true
	}
}

func TestOIDCUsernameFallback(t *testing.T) {
	db := setupOIDCResolutionStore(t)
	ctx := t.Context()
	const issuer = "https://issuer.example/"
	err := db.WithTx(ctx, false, func(tx *sql.Tx) error {
		for i := 1; i <= 50; i++ {
			name := "alex"
			if i > 1 {
				name = fmt.Sprintf("alex-%d", i)
			}
			if _, err := store.CreateUser(ctx, tx, store.CreateUserInput{Username: name, Role: store.RoleUser}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	claims := oidcClaims{Subject: "profile-1", Raw: map[string]any{"preferred_username": "alex"}}
	user, code := resolveOIDCUser(ctx, issuer, claims)
	if code != "" || !strings.HasPrefix(user.Username, "oidc-user-") {
		t.Fatalf("all 50 preferred names already taken: name=%q code=%q", user.Username, code)
	}

	// Simulate a local account occupying the derived name. Resolving the
	// same subject again must still create its own account.
	err = db.WithTx(ctx, false, func(tx *sql.Tx) error {
		if err := store.DeleteUser(ctx, tx, user.ID); err != nil {
			return err
		}
		_, err := store.CreateUser(ctx, tx, store.CreateUserInput{Username: user.Username, Role: store.RoleAdmin})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	claims.Raw = nil
	newUser, code := resolveOIDCUser(ctx, issuer, claims)
	if code != "" || newUser.Username != user.Username+"-2" || newUser.Role != store.RoleUser {
		t.Fatalf("derived name already taken: name=%q role=%q code=%q", newUser.Username, newUser.Role, code)
	}
	for _, identity := range []struct{ issuer, subject string }{
		{issuer, "profile-2"}, {"https://other.example/", claims.Subject},
	} {
		other, code := resolveOIDCUser(ctx, identity.issuer, oidcClaims{Subject: identity.subject})
		if code != "" || other.ID == newUser.ID || !strings.HasPrefix(other.Username, "oidc-user-") ||
			strings.HasPrefix(other.Username, user.Username) {
			t.Errorf("distinct identity: name=%q code=%q", other.Username, code)
		}
	}
}

func TestOIDCUserResolutionRollsBack(t *testing.T) {
	db := setupOIDCResolutionStore(t)
	ctx := t.Context()
	const issuer = "https://issuer.example/"
	claims := oidcClaims{Subject: "a", Email: "alex@example.org"}
	oidcCfg.AutoCreate = false
	if _, code := resolveOIDCUser(ctx, issuer, claims); code != "not_registered" {
		t.Fatalf("unexpected unregistered login result: %s", code)
	}
	oidcCfg.AutoCreate = true
	_, err := db.DB.Exec("CREATE TRIGGER interrupted BEFORE INSERT ON oidc_identities BEGIN SELECT RAISE(ABORT, 'cannot create identity'); END")
	if err != nil {
		t.Fatal(err)
	}
	if _, code := resolveOIDCUser(ctx, issuer, claims); code != "internal_error" {
		t.Fatalf("unexpected result when identity insert fails: %s", code)
	}
	if err := db.WithTx(ctx, true, func(tx *sql.Tx) error {
		_, err := store.GetUserByUsername(ctx, tx, "alex")
		return err
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("partial user survived rollback: %v", err)
	}
	if _, err := db.DB.Exec("DROP TRIGGER interrupted"); err != nil {
		t.Fatal(err)
	}
	user, code := resolveOIDCUser(ctx, issuer, claims)
	if code != "" || user.Username != "alex" {
		t.Fatalf("retry: name=%q code=%q", user.Username, code)
	}
}
