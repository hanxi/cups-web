package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"cups-web/internal/store"
)

// authConfigPayload 组装 GET /api/auth/config 的响应。
// /api/public-settings 的 authConfig 字段复用同一份数据，避免两处漂移。
func authConfigPayload(ctx context.Context) map[string]any {
	caps := hardwareCapabilities(ctx)
	resp := map[string]any{
		"passkeyEnabled": passkeyCfg.Enabled,
		"oidcEnabled":    oidcCfg.Enabled,
		"localDevices":   localDevicesAvailable(),
		"capabilities": map[string]bool{
			"nativeConversion": !webLite, "scheduledPrinting": !webLite,
			"scanning": caps.Scanning, "driverManagement": caps.Drivers,
		},
	}
	if oidcCfg.Enabled {
		resp["localLogin"] = oidcCfg.LocalLogin
		resp["oidcButtonText"] = oidcCfg.ButtonText
	}
	return resp
}

// publicSettingsHandler 返回登录前也需要展示的少量前端可读设置：
//   - customCss：登录页 / 主界面都会应用（Issue #57）。
//   - guestMode：前端据此决定登录页是否自动登入访客（Issue #55）。
//   - version：与 /api/version 返回的版本号一致（Issue #26）。
//   - authConfig：与 /api/auth/config 返回一致，登录页据此决定登录方式。
//
// 未登录用户也会命中这些设置，所以必须走公开接口而不是 /api/admin/settings。
func publicSettingsHandler(w http.ResponseWriter, r *http.Request) {
	var customCSS string
	var guestMode int64
	var preprocessCmd string
	_ = appStore.WithTx(r.Context(), true, func(tx *sql.Tx) error {
		if v, err := store.GetSettingString(r.Context(), tx, store.SettingCustomCSS, ""); err == nil {
			customCSS = v
		}
		if v, err := store.GetSettingInt(r.Context(), tx, store.SettingGuestMode, 0); err == nil {
			guestMode = v
		}
		if v, err := store.GetSettingString(r.Context(), tx, store.SettingUploadPreprocessCmd, ""); err == nil {
			preprocessCmd = v
		}
		return nil
	})
	writeJSON(w, map[string]interface{}{
		"customCss":           customCSS,
		"guestMode":           guestMode != 0,
		"preprocessAvailable": !webLite && strings.TrimSpace(preprocessCmd) != "",
		"version":             Version,
		"authConfig":          authConfigPayload(r.Context()),
	})
}
