package main

import "testing"

func TestParseOIDCConfig(t *testing.T) {
	base := map[string]string{
		"OIDC_ENABLED":      "true",
		"OIDC_ISSUER":       "https://id.example.com/",
		"OIDC_CLIENT_ID":    "cid",
		"OIDC_REDIRECT_URL": "https://cups.example.com/api/oidc/callback",
	}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range base {
			m[a] = b
		}
		m[k] = v
		return m
	}

	if cfg, err := parseOIDCConfig(envMap(nil)); err != nil || cfg.Enabled || cfg.LocalLogin != localLoginAll {
		t.Fatalf("disabled should be no-op: %+v %v", cfg, err)
	}
	cfg, err := parseOIDCConfig(envMap(base))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Issuer != "https://id.example.com/" || !cfg.AutoCreate || cfg.UsernameClaim != "preferred_username" || len(cfg.Scopes) != 3 {
		t.Fatalf("defaults wrong: %+v", cfg)
	}
	if _, err := parseOIDCConfig(envMap(map[string]string{"OIDC_ENABLED": "true"})); err == nil {
		t.Fatal("missing required should fail")
	}
	if _, err := parseOIDCConfig(envMap(with("OIDC_LOCAL_LOGIN", "nope"))); err == nil {
		t.Fatal("bad local login should fail")
	}
	if _, err := parseOIDCConfig(envMap(with("OIDC_ISSUER", "ftp://x"))); err == nil {
		t.Fatal("bad issuer should fail")
	}
	cfg, _ = parseOIDCConfig(envMap(with("OIDC_AUTO_CREATE", "false")))
	if cfg.AutoCreate {
		t.Fatal("auto create should be off")
	}
}

func TestLocalLoginAllowed(t *testing.T) {
	cases := []struct {
		cfg  oidcConfig
		user string
		want bool
	}{
		{oidcConfig{Enabled: false, LocalLogin: localLoginOff}, "bob", true},
		{oidcConfig{Enabled: true, LocalLogin: localLoginAll}, "bob", true},
		{oidcConfig{Enabled: true, LocalLogin: localLoginAdminOnly}, "bob", false},
		{oidcConfig{Enabled: true, LocalLogin: localLoginAdminOnly}, "admin", true},
		{oidcConfig{Enabled: true, LocalLogin: localLoginOff}, "admin", false},
	}
	for i, c := range cases {
		if got := c.cfg.localLoginAllowed(c.user); got != c.want {
			t.Errorf("case %d: got %v want %v", i, got, c.want)
		}
	}
}

func TestClaimStrings(t *testing.T) {
	got := claimStrings([]any{"a", 1, "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("got %v", got)
	}
	if g := claimStrings("x"); len(g) != 1 || g[0] != "x" {
		t.Fatalf("got %v", g)
	}
}

func TestMergeUserInfoClaims(t *testing.T) {
	raw := map[string]any{"sub": "a", "email": "x@y"}
	mergeUserInfoClaims(raw, map[string]any{"email": "evil", "groups": []any{"g"}})
	if raw["email"] != "x@y" || raw["groups"] == nil {
		t.Fatalf("merge wrong: %v", raw)
	}
}

func TestIsReservedUsername(t *testing.T) {
	for _, n := range []string{"guest", "Guest", "ADMIN"} {
		if !isReservedUsername(n) {
			t.Errorf("%s should be reserved", n)
		}
	}
	if isReservedUsername("alice") {
		t.Error("alice not reserved")
	}
}
