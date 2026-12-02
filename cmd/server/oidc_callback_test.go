package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"cups-web/internal/auth"
	"cups-web/internal/store"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestOIDCCallbackClaims(t *testing.T) {
	const issuer, subject, clientID = "https://id.example.test", "staff-1", "cups-web"
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	publicKeys := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public()}}}
	admins := []string{"admins"}
	userWithGroups := map[string]any{"sub": subject, "groups": admins}

	for _, tc := range []struct {
		name          string
		idGroups      any
		omitSubject   bool
		userInfo      map[string]any
		userInfoDown  bool
		noRoleMapping bool
		allowedGroup  string
		wantRole      string
		wantError     string
	}{
		{name: "groups from UserInfo", userInfo: userWithGroups, allowedGroup: "admins", wantRole: "admin"},
		{name: "null token groups filled from UserInfo", idGroups: []string(nil), userInfo: userWithGroups, allowedGroup: "admins", wantRole: "admin"},
		{name: "confirmed empty groups remove admin", userInfo: map[string]any{"sub": subject, "groups": []string{}}, wantRole: "user"},
		{name: "confirmed nonmember cannot enter", userInfo: map[string]any{"sub": subject}, allowedGroup: "admins", wantRole: "admin", wantError: "not_allowed"},
		{name: "UserInfo outage preserves admin", userInfoDown: true, wantRole: "admin", wantError: "provider_unavailable"},
		{name: "null token groups and UserInfo outage preserve admin", idGroups: []string(nil), userInfoDown: true, wantRole: "admin", wantError: "provider_unavailable"},
		{name: "UserInfo subject mismatch preserves admin", userInfo: map[string]any{"sub": "other"}, wantRole: "admin", wantError: "provider_unavailable"},
		{name: "trusted token groups survive UserInfo outage", idGroups: admins, userInfoDown: true, allowedGroup: "admins", wantRole: "admin"},
		{name: "explicit empty token groups take precedence", idGroups: []string{}, userInfo: userWithGroups, wantRole: "user"},
		{name: "profile lookup is optional without group policy", noRoleMapping: true, userInfoDown: true, wantRole: "admin"},
		{name: "provider only issues ID tokens", idGroups: admins, allowedGroup: "admins", wantRole: "admin"},
		{name: "ID token only provider omits groups for nonmember", wantRole: "user"},
		{name: "missing ID token subject", omitSubject: true, userInfo: userWithGroups, wantRole: "admin", wantError: "invalid_token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := store.Open(ctx, ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			db.DB.SetMaxOpenConns(1)
			oldStore, oldCfg, oldProvider := appStore, oidcCfg, oidcProvider
			t.Cleanup(func() {
				appStore, oidcCfg, oidcProvider = oldStore, oldCfg, oldProvider
				db.Close()
			})
			appStore = db
			if err := auth.SetupSecureCookie(db.DB); err != nil {
				t.Fatal(err)
			}
			if err := db.WithTx(ctx, false, func(tx *sql.Tx) error {
				u, err := store.CreateUser(ctx, tx, store.CreateUserInput{Username: "staff", Role: "admin"})
				if err != nil {
					return err
				}
				return store.LinkOIDCIdentity(ctx, tx, u.ID, issuer, subject)
			}); err != nil {
				t.Fatal(err)
			}

			claims := map[string]any{"iss": issuer, "aud": clientID, "exp": time.Now().Add(time.Minute).Unix(), "nonce": "test-nonce"}
			if !tc.omitSubject {
				claims["sub"] = subject
			}
			if tc.idGroups != nil {
				claims["groups"] = tc.idGroups
			}
			idToken, err := jwt.Signed(signer).Claims(claims).Serialize()
			if err != nil {
				t.Fatal(err)
			}
			idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/token":
					if r.FormValue("code_verifier") != "test-verifier" {
						http.Error(w, "invalid verifier", http.StatusBadRequest)
						return
					}
					json.NewEncoder(w).Encode(map[string]string{"access_token": "test-access", "token_type": "Bearer", "id_token": idToken})
				case "/keys":
					json.NewEncoder(w).Encode(publicKeys)
				case "/userinfo":
					if tc.userInfoDown {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					json.NewEncoder(w).Encode(tc.userInfo)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(idp.Close)
			endpoints := oidc.ProviderConfig{IssuerURL: issuer, TokenURL: idp.URL + "/token", JWKSURL: idp.URL + "/keys", Algorithms: []string{"ES256"}}
			if tc.userInfo != nil || tc.userInfoDown {
				endpoints.UserInfoURL = idp.URL + "/userinfo"
			}
			oidcProvider = endpoints.NewProvider(ctx)
			oidcCfg = oidcConfig{Enabled: true, ClientID: clientID, AllowedGroup: tc.allowedGroup, AutoCreate: true}
			if !tc.noRoleMapping {
				oidcCfg.AdminGroup = "admins"
			}

			req := httptest.NewRequest(http.MethodGet, "/api/oidc/callback?state=test-state&code=test-code", nil)
			req.AddCookie(&http.Cookie{Name: oidcFlowCookieName("test-state"), Value: "test-state.test-nonce.test-verifier"})
			w := httptest.NewRecorder()
			oidcCallbackHandler(w, req)
			resp := w.Result()
			defer resp.Body.Close()
			wantLocation := "/"
			if tc.wantError != "" {
				wantLocation = "/#/login?oidc_error=" + tc.wantError
			}
			if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != wantLocation {
				t.Fatalf("callback = %d %q, want 302 %q", resp.StatusCode, resp.Header.Get("Location"), wantLocation)
			}
			sessionReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
			for _, cookie := range resp.Cookies() {
				sessionReq.AddCookie(cookie)
			}
			flow, err := sessionReq.Cookie(oidcFlowCookieName("test-state"))
			if err != nil || flow.Value != "" {
				t.Fatal("matched callback must clear the flow cookie")
			}
			sess, sessionErr := auth.GetSession(sessionReq)
			_, csrfErr := sessionReq.Cookie("csrf_token")
			if tc.wantError == "" {
				if sessionErr != nil || csrfErr != nil || sess.Username != "staff" || sess.Role != tc.wantRole {
					t.Fatalf("expected session and CSRF for staff with role %q", tc.wantRole)
				}
			} else if sessionErr == nil || csrfErr == nil {
				t.Fatal("failed callback issued a session or CSRF cookie")
			}
			var role string
			if err := db.DB.QueryRow("SELECT role FROM users WHERE username = 'staff'").Scan(&role); err != nil || role != tc.wantRole {
				t.Fatalf("stored role = %q, %v; want %q", role, err, tc.wantRole)
			}
			var count int
			if err := db.DB.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil || count != 1 {
				t.Fatalf("user count = %d, %v; want 1", count, err)
			}
		})
	}
}

func TestOIDCCallbackOverlappingTabs(t *testing.T) {
	oldCfg, oldProvider := oidcCfg, oidcProvider
	t.Cleanup(func() { oidcCfg, oidcProvider = oldCfg, oldProvider })
	oidcProvider = (&oidc.ProviderConfig{AuthURL: "https://id.example.test/authorize"}).NewProvider(context.Background())
	oidcCfg = oidcConfig{Enabled: true, ClientID: "cups-web"}

	callbackURL, _ := url.Parse("https://cups.example.test/api/oidc/callback")
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	visit := func(target string, handler http.HandlerFunc) *http.Response {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		for _, cookie := range jar.Cookies(req.URL) {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler(w, req)
		resp := w.Result()
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	start := func() string {
		t.Helper()
		resp := visit("https://cups.example.test/api/oidc/login", oidcLoginHandler)
		redirect, err := resp.Location()
		if err != nil || redirect.Query().Get("state") == "" {
			t.Fatal("login did not redirect with state")
		}
		jar.SetCookies(callbackURL, resp.Cookies())
		return redirect.Query().Get("state")
	}
	// 模拟 IdP 页面取消，既走真实 state 校验，又无需外部 token 端点。
	cancel := func(state string) *http.Response {
		return visit(callbackURL.String()+"?error=access_denied&state="+url.QueryEscape(state), oidcCallbackHandler)
	}
	assertConsumed := func(resp *http.Response, name string) {
		t.Helper()
		cookies := resp.Cookies()
		if resp.Header.Get("Location") != "/#/login?oidc_error=access_denied" || len(cookies) != 1 || cookies[0].Name != name || cookies[0].MaxAge >= 0 {
			t.Fatal("callback did not accept state and expire only its own cookie")
		}
		jar.SetCookies(callbackURL, cookies)
	}
	assertObsolete := func(state string) {
		t.Helper()
		resp := cancel(state)
		if resp.Header.Get("Location") != "/#/login?oidc_error=invalid_state" || len(resp.Cookies()) != 0 {
			t.Fatal("obsolete callback changed a pending flow")
		}
	}

	first := start()
	lateResponse := cancel(first) // first tab sent its cookie before the second tab started
	second := start()
	assertConsumed(lateResponse, oidcFlowCookieName(first))
	assertObsolete(first)
	assertConsumed(cancel(second), oidcFlowCookieName(second))

	first, second = start(), start()
	assertConsumed(cancel(second), oidcFlowCookieName(second))
	assertConsumed(cancel(first), oidcFlowCookieName(first))

	// 升级前的 cookie 仍能使用，且不会干扰升级后的标签页。
	jar.SetCookies(callbackURL, []*http.Cookie{{Name: oidcFlowCookie, Value: "legacy.nonce.verifier", Path: "/api/oidc"}})
	first = start()
	assertObsolete("unrelated")
	assertConsumed(cancel("legacy"), oidcFlowCookie)
	assertConsumed(cancel(first), oidcFlowCookieName(first))

	// 浏览器携带满额待处理流程时，新请求为自己留出一个位置。
	var states []string
	for i := 0; i <= maxOIDCFlows; i++ {
		states = append(states, start())
	}
	if got := len(jar.Cookies(callbackURL)); got != maxOIDCFlows {
		t.Fatalf("pending flow cookies = %d, want %d", got, maxOIDCFlows)
	}
	assertObsolete(states[0])
	for _, state := range states[1:] {
		assertConsumed(cancel(state), oidcFlowCookieName(state))
	}
}
