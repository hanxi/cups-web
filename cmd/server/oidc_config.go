package main

import (
	"errors"
	"net/url"
	"strings"
)

// 本地账号密码登录模式（OIDC_LOCAL_LOGIN）。
const (
	localLoginAll       = "true"       // 所有本地用户可用密码 / Passkey 登录（默认，向后兼容）
	localLoginAdminOnly = "admin-only" // 仅 admin 保留本地登录，作为 IdP 故障时的逃生通道
	localLoginOff       = "false"      // 彻底关闭，必须保证 IdP 可用
)

// oidcConfig 是 OIDC 登录的运行配置，全部来自环境变量。
type oidcConfig struct {
	Enabled       bool
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	Scopes        []string
	AdminGroup    string
	AllowedGroup  string
	AutoCreate    bool
	UsernameClaim string
	LocalLogin    string
	ButtonText    string
}

// parseOIDCConfig 读取并校验配置。未开启时不做任何校验，保证旧部署零影响。
func parseOIDCConfig(getenv func(string) string) (oidcConfig, error) {
	cfg := oidcConfig{
		Enabled:       envBool(getenv("OIDC_ENABLED")),
		LocalLogin:    localLoginAll,
		AutoCreate:    true,
		UsernameClaim: "preferred_username",
	}
	if !cfg.Enabled {
		return cfg, nil
	}
	cfg.Issuer = strings.TrimRight(strings.TrimSpace(getenv("OIDC_ISSUER")), "/")
	cfg.ClientID = strings.TrimSpace(getenv("OIDC_CLIENT_ID"))
	cfg.ClientSecret = strings.TrimSpace(getenv("OIDC_CLIENT_SECRET"))
	cfg.RedirectURL = strings.TrimSpace(getenv("OIDC_REDIRECT_URL"))
	cfg.AdminGroup = strings.TrimSpace(getenv("OIDC_ADMIN_GROUP"))
	cfg.AllowedGroup = strings.TrimSpace(getenv("OIDC_ALLOWED_GROUP"))
	cfg.ButtonText = strings.TrimSpace(getenv("OIDC_BUTTON_TEXT"))

	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.RedirectURL == "" {
		return cfg, errors.New("OIDC_ENABLED=true 需要设置 OIDC_ISSUER、OIDC_CLIENT_ID、OIDC_REDIRECT_URL")
	}
	for _, v := range []string{cfg.Issuer, cfg.RedirectURL} {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return cfg, errors.New("无效的 OIDC URL：" + v)
		}
	}

	cfg.Scopes = strings.Fields(strings.ReplaceAll(getenv("OIDC_SCOPES"), ",", " "))
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"profile", "email", "groups"}
	}
	if v := strings.TrimSpace(getenv("OIDC_AUTO_CREATE")); v != "" {
		cfg.AutoCreate = envBool(v)
	}
	if v := strings.TrimSpace(getenv("OIDC_USERNAME_CLAIM")); v != "" {
		cfg.UsernameClaim = v
	}
	switch v := strings.ToLower(strings.TrimSpace(getenv("OIDC_LOCAL_LOGIN"))); v {
	case "":
	case "true", "false", "admin-only":
		cfg.LocalLogin = v
	default:
		return cfg, errors.New("OIDC_LOCAL_LOGIN 只能是 true / admin-only / false")
	}
	return cfg, nil
}

// localLoginAllowed 判断某用户名能否走本地登录（密码 / Passkey）。
// OIDC 未开启时恒为 true。
func (c oidcConfig) localLoginAllowed(username string) bool {
	if !c.Enabled {
		return true
	}
	switch c.LocalLogin {
	case localLoginOff:
		return false
	case localLoginAdminOnly:
		return username == "admin"
	}
	return true
}
