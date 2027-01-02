package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"cups-web/internal/auth"
	"cups-web/internal/store"
)

const settingPrintDefaultPresetID = "print_default_preset_id"

var errPrintDefaultAdmin = errors.New("administrator required")

type printDefaultResponse struct {
	Preset *printPresetResponse `json:"preset"`
}

// loadPrintDefaultPreset 读取全站默认打印预置：未设置（或指向已删除的预置）时返回 nil。
// 单独接口与打印页首屏聚合接口共用同一份读取逻辑。
func loadPrintDefaultPreset(ctx context.Context) (*printPresetResponse, error) {
	var preset *printPresetResponse
	err := appStore.WithTx(ctx, true, func(tx *sql.Tx) error {
		id, err := store.GetSettingInt(ctx, tx, settingPrintDefaultPresetID, 0)
		if err != nil || id == 0 {
			return err
		}
		p, err := store.GetAdminPrintPreset(ctx, tx, id)
		if errors.Is(err, store.ErrPrintPresetNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		mapped := mapPrintPreset(p)
		preset = &mapped
		return nil
	})
	return preset, err
}

func printDefaultHandler(w http.ResponseWriter, r *http.Request) {
	preset, err := loadPrintDefaultPreset(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to load print default")
		return
	}
	writeJSON(w, printDefaultResponse{Preset: preset})
}

func adminUpdatePrintDefaultHandler(w http.ResponseWriter, r *http.Request) {
	sess, err := auth.GetSession(r)
	if err != nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var payload struct {
		PresetID *int64 `json:"presetId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&payload); err != nil ||
		payload.PresetID == nil || *payload.PresetID < 0 {
		writeJSONError(w, http.StatusBadRequest, "invalid preset id")
		return
	}

	ctx := r.Context()
	id := *payload.PresetID
	var resp printDefaultResponse
	err = appStore.WithTx(ctx, false, func(tx *sql.Tx) error {
		user, err := store.GetUserByID(ctx, tx, sess.UserID)
		if errors.Is(err, sql.ErrNoRows) || err == nil && user.Role != store.RoleAdmin {
			return errPrintDefaultAdmin
		}
		if err != nil {
			return err
		}
		if id != 0 {
			preset, err := store.GetPrintPreset(ctx, tx, id, user.ID)
			if err != nil {
				return err
			}
			mapped := mapPrintPreset(preset)
			resp.Preset = &mapped
		}
		return store.SetSettingInt(ctx, tx, settingPrintDefaultPresetID, id)
	})
	if errors.Is(err, errPrintDefaultAdmin) {
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return
	}
	if writePrintPresetTxError(w, err, "failed to save print default") {
		return
	}
	writeJSON(w, resp)
}
