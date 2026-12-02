package main

import (
	"context"
	"crypto/sha256"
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
	oidcFlowCookie = "oidc_flow" // 兼容升级前已开始的登录
	oidcFlowTTL    = 5 * time.Minute
	maxOIDCFlows   = 4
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
	trimOIDCFlowCookies(w, r)
	setOIDCFlowCookie(w, r, oidcFlowCookieName(state), state+"."+nonce+"."+verifier, int(oidcFlowTTL.Seconds()))
	http.Redirect(w, r, oidcOAuth2Config(p).AuthCodeURL(state,
		oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

// state 来自回调 URL，使用固定长度的摘要构造合法的 cookie 名。
func oidcFlowCookieName(state string) string {
	sum := sha256.Sum256([]byte(state))
	return fmt.Sprintf("%s_%x", oidcFlowCookie, sum[:16])
}

func trimOIDCFlowCookies(w http.ResponseWriter, r *http.Request) {
	// 浏览器对相同 Path 的 cookie 通常按创建顺序发送，优先保留较新的流程。
	cookies := r.Cookies()
	seen := 0
	for i := len(cookies) - 1; i >= 0; i-- {
		c := cookies[i]
		if c.Name != oidcFlowCookie {
			if !strings.HasPrefix(c.Name, oidcFlowCookie+"_") {
				continue
			}
			state, _, ok := strings.Cut(c.Value, ".")
			if !ok || c.Name != oidcFlowCookieName(state) {
				continue
			}
		}
		seen++
		if seen >= maxOIDCFlows {
			setOIDCFlowCookie(w, r, c.Name, "", -1)
		}
	}
}

func setOIDCFlowCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/api/oidc",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   auth.CookieSecure(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// oidcFail 回到登录页，错误码经 hash query 交给前端本地化。
func oidcFail(w http.ResponseWriter, r *http.Request, code string) {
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
	state := r.URL.Query().Get("state")
	c, err := r.Cookie(oidcFlowCookieName(state))
	if err != nil {
		c, err = r.Cookie(oidcFlowCookie)
	}
	var parts []string
	if err == nil {
		parts = strings.Split(c.Value, ".")
	}
	if len(parts) != 3 || state == "" || state != parts[0] || parts[1] == "" || parts[2] == "" {
		oidcFail(w, r, "invalid_state")
		return
	}
	// 只有匹配的回调才能消费流程，避免旧标签页清除新标签页的 cookie。
	setOIDCFlowCookie(w, r, c.Name, "", -1)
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
	if err == nil && (idt.Subject == "" || idt.Nonce != nonce) {
		err = errors.New("id_token missing subject or nonce mismatch")
	}
	if err != nil {
		log.Printf("[oidc] id_token verify failed: %v", err)
		oidcFail(w, r, "invalid_token")
		return
	}
	var raw map[string]any
	if err := idt.Claims(&raw); err != nil {
		oidcFail(w, r, "invalid_token")
		return
	}
	if p.UserInfoEndpoint() != "" {
		// 角色映射或准入依赖 UserInfo 补组时，查询失败不能当成空组。
		extra, err := fetchOIDCUserInfo(ctx, p, tok, idt.Subject)
		if err != nil {
			log.Print("[oidc] userinfo unavailable or invalid")
			if raw["groups"] == nil && (oidcCfg.AdminGroup != "" || oidcCfg.AllowedGroup != "") {
				oidcFail(w, r, "provider_unavailable")
				return
			}
		} else {
			mergeUserInfoClaims(raw, extra)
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
	sess := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	if err := auth.SetSession(w, r, sess); err != nil {
		oidcFail(w, r, "session_error")
		return
	}
	http.SetCookie(w, auth.NewCSRFCookie(r, randomToken()))
	http.Redirect(w, r, "/", http.StatusFound)
}

func fetchOIDCUserInfo(ctx context.Context, p *oidc.Provider, tok *oauth2.Token, subject string) (map[string]any, error) {
	ui, err := p.UserInfo(ctx, oauth2.StaticTokenSource(tok))
	if err != nil {
		return nil, err
	}
	if ui.Subject != subject {
		return nil, errors.New("userinfo sub mismatch")
	}
	var claims map[string]any
	err = ui.Claims(&claims)
	return claims, err
}

// resolveOIDCUser 按 (issuer, sub) 找到或创建本地用户，并按组同步角色。
// 绝不按用户名自动绑定已存在的本地账号，否则 IdP 里同名用户即可接管本地管理员。
func resolveOIDCUser(ctx context.Context, issuer string, c oidcClaims) (store.User, string) {
	var user store.User
	notRegistered := errors.New("OIDC identity not registered")
	newPasswordHash := sync.OnceValues(func() ([]byte, error) {
		return bcrypt.GenerateFromPassword([]byte(randomToken()), bcrypt.DefaultCost)
	})
	err := appStore.WithRetryableWriteTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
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
			return notRegistered
		}
		hash, err := newPasswordHash()
		if err != nil {
			return err
		}
		name, err := availableOIDCUsername(ctx, tx, issuer, c)
		if err != nil {
			return err
		}
		user, err = store.CreateUser(ctx, tx, store.CreateUserInput{
			Username: name, PasswordHash: string(hash), Role: wantRole, Email: c.Email,
		})
		if err != nil {
			return err
		}
		return store.LinkOIDCIdentity(ctx, tx, user.ID, issuer, c.Subject)
	})
	if errors.Is(err, notRegistered) {
		return store.User{}, "not_registered"
	}
	if err != nil {
		log.Printf("[oidc] resolve user failed: %v", err)
		return store.User{}, "internal_error"
	}
	return user, ""
}

func availableOIDCUsername(ctx context.Context, tx *sql.Tx, issuer string, c oidcClaims) (string, error) {
	base := sanitizeUsername(claimString(c.Raw, oidcCfg.UsernameClaim))
	if base == "" {
		localPart, _, _ := strings.Cut(c.Email, "@")
		base = sanitizeUsername(localPart)
	}
	digest := sha256.Sum256([]byte(issuer + "\x00" + c.Subject))
	fallback := fmt.Sprintf("oidc-user-%x", digest[:12])
	if base == "" {
		base = fallback
	}
	for i := 1; ; i++ {
		// Keep the existing numbered names for common collisions, then switch
		// to a per-identity name so the shared prefix cannot be exhausted.
		if i == 51 && base != fallback {
			base = fallback
			i = 1
		}
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		if isReservedUsername(name) {
			continue
		}
		_, err := store.GetUserByUsername(ctx, tx, name)
		if errors.Is(err, sql.ErrNoRows) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
}

// IdP 可能省略可选 claim 或将其设为 null；显式返回的空组仍然优先。
func mergeUserInfoClaims(raw, extra map[string]any) {
	for k, v := range extra {
		if raw[k] == nil {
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
