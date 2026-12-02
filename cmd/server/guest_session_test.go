package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"cups-web/internal/auth"
	"cups-web/internal/store"
)

func TestConcurrentGuestFirstVisit(t *testing.T) {
	ctx := t.Context()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "guest.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	prev := appStore
	appStore = s
	t.Cleanup(func() { appStore = prev; s.Close() })
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		return store.SetSettingInt(ctx, tx, store.SettingGuestMode, 1)
	}); err != nil {
		t.Fatal(err)
	}

	const visitors = 4
	start := make(chan struct{})
	ids := make(chan int64, visitors)
	for range visitors {
		go func() {
			<-start
			user, ok := loadOrCreateGuest(ctx)
			if !ok || user.Role != store.RoleUser || !user.Protected {
				ids <- 0
				return
			}
			ids <- user.ID
		}()
	}
	close(start)
	first := <-ids
	if first == 0 {
		t.Error("first visitor did not receive a managed guest account")
	}
	for i := 1; i < visitors; i++ {
		if id := <-ids; id != first {
			t.Errorf("concurrent visitors got different IDs: %d and %d", first, id)
		}
	}
}

func TestGuestSessionEligibility(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enabled   bool
		role      string
		protected bool
		wantGuest bool
	}{
		{name: "disabled"},
		{name: "create managed guest", enabled: true, wantGuest: true},
		{name: "reuse managed guest", enabled: true, role: store.RoleUser, protected: true, wantGuest: true},
		{name: "unmanaged account", enabled: true, role: store.RoleUser},
		{name: "wrong role", enabled: true, role: store.RoleAdmin, protected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, err := store.Open(ctx, ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			prev := appStore
			appStore = s
			t.Cleanup(func() { appStore = prev; s.Close() })
			if err := auth.SetupSecureCookie(s.DB); err != nil {
				t.Fatal(err)
			}
			if tc.enabled {
				err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
					if err := store.SetSettingInt(ctx, tx, store.SettingGuestMode, 1); err != nil {
						return err
					}
					if tc.role == "" {
						return nil
					}
					_, err := store.CreateUser(ctx, tx, store.CreateUserInput{
						Username: guestUsername, Role: tc.role, Protected: tc.protected,
					})
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			rec := httptest.NewRecorder()
			SessionHandler(rec, httptest.NewRequest(http.MethodGet, "/api/session", nil))
			if !tc.wantGuest {
				if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
					t.Fatalf("want 401 without cookies, got status %d and %d cookies", rec.Code, len(rec.Result().Cookies()))
				}
				return
			}
			var sess auth.Session
			if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || sess.UserID == 0 || sess.Username != guestUsername || sess.Role != store.RoleUser {
				t.Fatalf("unexpected guest session: status %d, session %+v", rec.Code, sess)
			}
			next := httptest.NewRequest(http.MethodGet, "/api/session", nil)
			for _, cookie := range rec.Result().Cookies() {
				next.AddCookie(cookie)
			}
			if signed, err := auth.GetSession(next); err != nil || signed != sess {
				t.Fatalf("response and signed session differ: %+v, %v", signed, err)
			}
		})
	}
}
