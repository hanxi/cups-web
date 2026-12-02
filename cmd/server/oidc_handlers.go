package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"cups-web/internal/auth"
	"cups-web/internal/store"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gorilla/mux"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/oauth2"
)

// OIDC 登录：与密码 / Passkey 一样只是「建立 session 的另一种方式」，校验通过后走
// auth.SetSession + CSRF cookie，下游鉴权无需改动。路由仅在 OIDC_ENABLED=true 时注册。

const (
	oidcFlowCookie = "oidc_flow"
	oidcFlowTTL    = 5 * time.Minute
)

var (
	oidcCfg oidcConfig

	oidcMu       sync.Mutex
	oidcProvider *oidc.Provider
)

func initOIDC(getenv func(string) string) error {
	cfg, err := parseOIDCConfig(getenv)
	if err != nil {
		return err
	}
	oidcCfg = cfg
	oidcProvider = nil
	return nil
}

func registerOIDCRoutes(api *mux.Router) {
	if !oidcCfg.Enabled {
		return
	}
	api.HandleFunc("/oidc/login", oidcLoginHandler).Methods("GET")
	api.HandleFunc("/oidc/callback", oidcCallbackHandler).Methods("GET")
}

// getOIDCProvider 懒加载 discovery：IdP 暂时不可用时不拖垮启动，下次请求再重试。
func getOIDCProvider(ctx context.Context) (*oidc.Provider, error) {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	if oidcProvider != nil {
		return oidcProvider, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p, err := oidc.NewProvider(ctx, oidcCfg.Issuer)
	if err != nil {
		return nil, err
	}
	oidcProvider = p
	return p, nil
}

func oidcOAuth2Config(p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     oidcCfg.ClientID,
		ClientSecret: oidcCfg.ClientSecret,
		RedirectURL:  oidcCfg.RedirectURL,
		Endpoint:     p.Endpoint(),
		Scopes:       append([]string{oidc.ScopeOpenID}, oidcCfg.Scopes...),
	}
}

func oidcLoginHandler(w http.ResponseWriter, r *http.Request) {
	p, err := getOIDCProvider(r.Context())
	if err != nil {
		log.Printf("[oidc] discovery failed: %v", err)
		oidcFail(w, r, "provider_unavailable")
		return
	}
	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	// state / nonce / PKCE verifier 放在短期 HttpOnly cookie 里，回调时比对。
	// SameSite=Lax 允许从 IdP 顶层 GET 跳转回来时携带。
	http.SetCookie(w, &http.Cookie{
		Name:     oidcFlowCookie,
		Value:    state + "." + nonce + "." + verifier,
		Path:     "/api/oidc",
		MaxAge:   int(oidcFlowTTL.Seconds()),
		HttpOnly: true,
		Secure:   auth.CookieSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, oidcOAuth2Config(p).AuthCodeURL(state,
		oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func clearOIDCFlowCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcFlowCookie,
		Value:    "",
		Path:     "/api/oidc",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   auth.CookieSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// oidcFail 清掉流程 cookie 并回到登录页，错误码经 hash query 交给前端本地化。
func oidcFail(w http.ResponseWriter, r *http.Request, code string) {
	clearOIDCFlowCookie(w, r)
	http.Redirect(w, r, "/#/login?oidc_error="+url.QueryEscape(code), http.StatusFound)
}

type oidcClaims struct {
	Subject string
	Name    string
	Email   string
	Groups  []string
	Raw     map[string]any
}

func oidcCallbackHandler(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(oidcFlowCookie)
	parts := []string{}
	if err == nil {
		parts = strings.Split(c.Value, ".")
	}
	if len(parts) != 3 || r.URL.Query().Get("state") != parts[0] || parts[0] == "" {
		oidcFail(w, r, "invalid_state")
		return
	}
	nonce, verifier := parts[1], parts[2]
	if e := r.URL.Query().Get("error"); e != "" {
		oidcFail(w, r, "access_denied")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		oidcFail(w, r, "invalid_state")
		return
	}

	p, err := getOIDCProvider(r.Context())
	if err != nil {
		log.Printf("[oidc] discovery failed: %v", err)
		oidcFail(w, r, "provider_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	tok, err := oidcOAuth2Config(p).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		log.Printf("[oidc] token exchange failed: %v", err)
		oidcFail(w, r, "exchange_failed")
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: oidcCfg.ClientID}).Verify(ctx, rawID)
	if err != nil || idt.Nonce != nonce {
		log.Printf("[oidc] id_token verify failed: %v", err)
		oidcFail(w, r, "invalid_token")
		return
	}
	var raw map[string]any
	if err := idt.Claims(&raw); err != nil {
		oidcFail(w, r, "invalid_token")
		return
	}
	// 部分 IdP 的 ID Token 不带 profile / groups，补查 userinfo（失败不致命）。
	if ui, err := p.UserInfo(ctx, oauth2.StaticTokenSource(tok)); err == nil {
		// OIDC Core §5.3.2：UserInfo 的 sub 必须与 ID Token 一致才可采用。
		var extra map[string]any
		if ui.Subject == idt.Subject && ui.Claims(&extra) == nil {
			mergeUserInfoClaims(raw, extra)
		} else if ui.Subject != idt.Subject {
			log.Printf("[oidc] userinfo sub mismatch, ignoring userinfo claims")
		}
	}
	claims := oidcClaims{Subject: idt.Subject, Raw: raw, Groups: claimStrings(raw["groups"])}
	claims.Email, _ = raw["email"].(string)

	if oidcCfg.AllowedGroup != "" && !containsString(claims.Groups, oidcCfg.AllowedGroup) {
		oidcFail(w, r, "not_allowed")
		return
	}

	user, errCode := resolveOIDCUser(r.Context(), idt.Issuer, claims)
	if errCode != "" {
		oidcFail(w, r, errCode)
		return
	}
	clearOIDCFlowCookie(w, r)
	sess := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	if err := auth.SetSession(w, r, sess); err != nil {
		oidcFail(w, r, "session_error")
		return
	}
	http.SetCookie(w, auth.NewCSRFCookie(r, randomToken()))
	http.Redirect(w, r, "/", http.StatusFound)
}

// resolveOIDCUser 按 (issuer, sub) 找到或创建本地用户，并按组同步角色。
// 绝不按用户名自动绑定已存在的本地账号，否则 IdP 里同名用户即可接管本地管理员。
func resolveOIDCUser(ctx context.Context, issuer string, c oidcClaims) (store.User, string) {
	var user store.User
	errCode := ""
	err := appStore.WithTx(ctx, false, func(tx *sql.Tx) error {
		wantRole := store.RoleUser
		if oidcCfg.AdminGroup != "" && containsString(c.Groups, oidcCfg.AdminGroup) {
			wantRole = store.RoleAdmin
		}
		existing, err := store.GetUserByOIDCIdentity(ctx, tx, issuer, c.Subject)
		if err == nil {
			// 仅在配置了管理员组时才同步角色；受保护账号不被覆盖。
			if oidcCfg.AdminGroup != "" && !existing.Protected && existing.Role != wantRole {
				existing, err = store.UpdateUser(ctx, tx, store.UpdateUserInput{
					ID: existing.ID, Username: existing.Username, Role: wantRole,
					ContactName: existing.ContactName, Phone: existing.Phone, Email: existing.Email,
				})
				if err != nil {
					return err
				}
			}
			user = existing
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !oidcCfg.AutoCreate {
			errCode = "not_registered"
			return nil
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(randomToken()), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		base := sanitizeUsername(claimString(c.Raw, oidcCfg.UsernameClaim))
		if base == "" {
			base = sanitizeUsername(strings.Split(c.Email, "@")[0])
		}
		if base == "" {
			base = "oidc-user"
		}
		for i := 1; i <= 50; i++ {
			name := base
			if i > 1 {
				name = fmt.Sprintf("%s-%d", base, i)
			}
			if isReservedUsername(name) {
				continue
			}
			if _, err := store.GetUserByUsername(ctx, tx, name); err == nil {
				continue
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			created, err := store.CreateUser(ctx, tx, store.CreateUserInput{
				Username: name, PasswordHash: string(hash), Role: wantRole, Email: c.Email,
			})
			if err != nil {
				return err
			}
			if err := store.LinkOIDCIdentity(ctx, tx, created.ID, issuer, c.Subject); err != nil {
				return err
			}
			user = created
			return nil
		}
		errCode = "username_conflict"
		return nil
	})
	if err != nil {
		log.Printf("[oidc] resolve user failed: %v", err)
		return store.User{}, "internal_error"
	}
	return user, errCode
}

// mergeUserInfoClaims 只补齐 ID Token 里缺失的 claim，不覆盖已有值。
func mergeUserInfoClaims(raw, extra map[string]any) {
	for k, v := range extra {
		if _, ok := raw[k]; !ok {
			raw[k] = v
		}
	}
}

// isReservedUsername 判断是否为保留账号名（不区分大小写）。
func isReservedUsername(name string) bool {
	return strings.EqualFold(name, guestUsername) || strings.EqualFold(name, "admin")
}

func sanitizeUsername(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len([]rune(out)) > 64 {
		out = string([]rune(out)[:64])
	}
	return out
}

func claimString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func claimStrings(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{t}
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}
