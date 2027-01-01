package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/mux"

	"cups-web/internal/auth"
	"cups-web/internal/middleware"
	"cups-web/internal/store"
)

func printPresetRequest(t *testing.T, method, path, body string, sess auth.Session) *httptest.ResponseRecorder {
	t.Helper()
	r := mux.NewRouter()
	r.HandleFunc("/print-presets", printPresetListHandler).Methods("GET")
	r.HandleFunc("/print-presets", printPresetCreateHandler).Methods("POST")
	r.HandleFunc("/print-presets/{id:[0-9]+}", printPresetUpdateHandler).Methods("PUT")
	r.HandleFunc("/print-presets/{id:[0-9]+}/default", printPresetDefaultHandler).Methods("PUT")
	r.HandleFunc("/print-presets/{id:[0-9]+}", printPresetDeleteHandler).Methods("DELETE")
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(auth.WithSession(req.Context(), sess))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestSitePrintDefault(t *testing.T) {
	s, user := scheduledTestStore(t)
	previousStore := appStore
	appStore = s
	t.Cleanup(func() { appStore = previousStore })

	ctx := context.Background()
	var admin store.User
	var shared, personal store.PrintPreset
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		var err error
		admin, err = store.CreateUser(ctx, tx, store.CreateUserInput{Username: "admin", PasswordHash: "unused", Role: store.RoleAdmin})
		if err != nil {
			return err
		}
		shared, err = store.CreatePrintPreset(ctx, tx, admin.ID, "A4 双面", `{"copies":1}`)
		if err != nil {
			return err
		}
		personal, err = store.CreatePrintPreset(ctx, tx, user.ID, "Personal", `{"copies":5}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	router := mux.NewRouter()
	router.Handle("/print-default", middleware.RequireSession(http.HandlerFunc(printDefaultHandler))).Methods("GET")
	router.Handle("/admin/print-default", middleware.RequireAdmin(middleware.ValidateCSRF(http.HandlerFunc(adminUpdatePrintDefaultHandler)))).Methods("PUT")
	adminSession := auth.Session{UserID: admin.ID, Username: admin.Username, Role: admin.Role}
	userSession := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	guest := auth.Session{UserID: user.ID, Username: guestUsername, Role: store.RoleUser}
	request := func(method, path, body string, session auth.Session, csrf bool, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if session.UserID != 0 {
			req = req.WithContext(auth.WithSession(req.Context(), session))
		}
		if csrf {
			req.AddCookie(&http.Cookie{Name: "csrf_token", Value: "test"})
			req.Header.Set("X-CSRF-Token", "test")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s as %s: got %d, want %d: %s", method, path, session.Username, rec.Code, want, rec.Body)
		}
		return strings.TrimSpace(rec.Body.String())
	}
	setDefault := func(id int64, session auth.Session, csrf bool, want int) {
		t.Helper()
		request("PUT", "/admin/print-default", `{"presetId":`+strconv.FormatInt(id, 10)+`}`, session, csrf, want)
	}
	getDefault := func() string {
		t.Helper()
		return request("GET", "/print-default", "", guest, false, http.StatusOK)
	}

	request("GET", "/print-default", "", auth.Session{}, false, http.StatusUnauthorized)
	if got := getDefault(); got != `{"preset":null}` {
		t.Fatalf("initial default: %s", got)
	}
	setDefault(shared.ID, adminSession, false, http.StatusForbidden)
	setDefault(shared.ID, guest, true, http.StatusForbidden)
	setDefault(personal.ID, userSession, true, http.StatusForbidden)
	setDefault(personal.ID, adminSession, true, http.StatusNotFound)
	setDefault(shared.ID, adminSession, true, http.StatusOK)
	if got := getDefault(); !strings.Contains(got, `"settings":{"copies":1}`) {
		t.Fatalf("shared default: %s", got)
	}
	presetPath := "/print-presets/" + strconv.FormatInt(shared.ID, 10)
	if rec := printPresetRequest(t, "PUT", presetPath, `{"settings":{"copies":2}}`, adminSession); rec.Code != http.StatusOK {
		t.Fatalf("update preset: %d %s", rec.Code, rec.Body)
	}
	if got := getDefault(); !strings.Contains(got, `"settings":{"copies":2}`) {
		t.Fatalf("updated default: %s", got)
	}
	setDefault(0, adminSession, true, http.StatusOK)
	if got := getDefault(); got != `{"preset":null}` {
		t.Fatalf("cleared default: %s", got)
	}
	setDefault(shared.ID, adminSession, true, http.StatusOK)
	if rec := printPresetRequest(t, "DELETE", presetPath, "", adminSession); rec.Code != http.StatusOK {
		t.Fatalf("delete preset: %d %s", rec.Code, rec.Body)
	}
	if got := getDefault(); got != `{"preset":null}` {
		t.Fatalf("deleted default: %s", got)
	}
}

func TestPrintPresetPersonalDefault(t *testing.T) {
	s, user := scheduledTestStore(t)
	previousStore := appStore
	appStore = s
	t.Cleanup(func() { appStore = previousStore })
	owner := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	create := func(name string) userPrintPresetResponse {
		t.Helper()
		rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"`+name+`","settings":{}}`, owner)
		if rec.Code != http.StatusOK {
			t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body)
		}
		var preset userPrintPresetResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &preset); err != nil {
			t.Fatal(err)
		}
		return preset
	}
	list := func(session auth.Session) []userPrintPresetResponse {
		t.Helper()
		rec := printPresetRequest(t, "GET", "/print-presets", "", session)
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		var presets []userPrintPresetResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &presets); err != nil {
			t.Fatal(err)
		}
		return presets
	}
	defaults := func(session auth.Session) map[int64]bool {
		t.Helper()
		result := map[int64]bool{}
		for _, preset := range list(session) {
			result[preset.ID] = preset.IsDefault
		}
		return result
	}
	setDefault := func(path string, value bool, session auth.Session, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := printPresetRequest(t, "PUT", path, `{"value":`+strconv.FormatBool(value)+`}`, session)
		if rec.Code != want {
			t.Fatalf("PUT %s %t as %s: got %d, want %d: %s", path, value, session.Username, rec.Code, want, rec.Body)
		}
		return rec
	}

	first := create("A4 双面")
	second := create("黑白")
	if first.IsDefault || second.IsDefault {
		t.Fatalf("new presets marked default: %+v %+v", first, second)
	}
	firstPath := "/print-presets/" + strconv.FormatInt(first.ID, 10) + "/default"
	secondPath := "/print-presets/" + strconv.FormatInt(second.ID, 10) + "/default"

	rec := setDefault(firstPath, true, owner, http.StatusOK)
	var updated userPrintPresetResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ID != first.ID || !updated.IsDefault {
		t.Fatalf("set default response: %+v", updated)
	}
	if got := defaults(owner); !got[first.ID] || got[second.ID] {
		t.Fatalf("after first default: %v", got)
	}

	if rec := setDefault(secondPath, true, owner, http.StatusOK); !strings.Contains(rec.Body.String(), `"isDefault":true`) {
		t.Fatalf("switch default response: %s", rec.Body)
	}
	if got := defaults(owner); got[first.ID] || !got[second.ID] {
		t.Fatalf("after switching default: %v", got)
	}

	rec = setDefault(secondPath, false, owner, http.StatusOK)
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.ID != second.ID || updated.IsDefault {
		t.Fatalf("clear default response: %+v", updated)
	}
	if got := defaults(owner); got[first.ID] || got[second.ID] {
		t.Fatalf("after clearing default: %v", got)
	}

	var other store.User
	var otherPreset store.PrintPreset
	if err := s.WithTx(context.Background(), false, func(tx *sql.Tx) error {
		var err error
		other, err = store.CreateUser(context.Background(), tx, store.CreateUserInput{Username: "other", PasswordHash: "unused", Role: store.RoleUser})
		if err != nil {
			return err
		}
		otherPreset, err = store.CreatePrintPreset(context.Background(), tx, other.ID, "别人的预置", "{}")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stranger := auth.Session{UserID: other.ID, Username: other.Username, Role: other.Role}
	otherPath := "/print-presets/" + strconv.FormatInt(otherPreset.ID, 10) + "/default"
	setDefault(otherPath, true, owner, http.StatusNotFound)
	setDefault(otherPath, false, owner, http.StatusNotFound)
	setDefault(firstPath, true, stranger, http.StatusNotFound)
	setDefault(otherPath, false, stranger, http.StatusOK)

	guest := auth.Session{UserID: user.ID, Username: guestUsername, Role: store.RoleUser}
	setDefault(firstPath, true, guest, http.StatusForbidden)

	for _, body := range []string{`{}`, `{"value":"true"}`, `not-json`} {
		if rec := printPresetRequest(t, "PUT", firstPath, body, owner); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid body %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if got := defaults(owner); got[first.ID] || got[second.ID] {
		t.Fatalf("failed requests changed defaults: %v", got)
	}
}

func TestPrintPresetCRUDAndOwnership(t *testing.T) {
	s, user := scheduledTestStore(t)
	previousStore := appStore
	appStore = s
	t.Cleanup(func() { appStore = previousStore })
	owner := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"  黑白双面  ","settings":{"isColor":false,"duplex":"two-sided-long-edge"}}`, owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created printPresetResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "黑白双面" || string(created.Settings) != `{"isColor":false,"duplex":"two-sided-long-edge"}` {
		t.Fatalf("unexpected preset: %+v %s", created, created.Settings)
	}
	path := "/print-presets/" + strconv.FormatInt(created.ID, 10)

	if rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"黑白双面","settings":{}}`, owner); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", rec.Code)
	}

	var other store.User
	if err := s.WithTx(context.Background(), false, func(tx *sql.Tx) error {
		var err error
		other, err = store.CreateUser(context.Background(), tx, store.CreateUserInput{Username: "other", PasswordHash: "unused", Role: store.RoleUser})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	stranger := auth.Session{UserID: other.ID, Username: other.Username, Role: other.Role}
	for _, method := range []string{"PUT", "DELETE"} {
		if rec := printPresetRequest(t, method, path, `{"name":"x"}`, stranger); rec.Code != http.StatusNotFound {
			t.Fatalf("%s by other user: %d", method, rec.Code)
		}
	}
	if rec := printPresetRequest(t, "GET", "/print-presets", "", stranger); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("other user sees presets: %s", rec.Body)
	}

	// 只改名时保留原参数。
	rec = printPresetRequest(t, "PUT", path, `{"name":"Mono"}`, owner)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"isColor":false`) || !strings.Contains(rec.Body.String(), `"name":"Mono"`) {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	// 只覆盖参数时保留名称。
	rec = printPresetRequest(t, "PUT", path, `{"settings":{"copies":2}}`, owner)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"Mono"`) || !strings.Contains(rec.Body.String(), `{"copies":2}`) {
		t.Fatalf("overwrite: %d %s", rec.Code, rec.Body)
	}
	if rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"Other","settings":{}}`, owner); rec.Code != http.StatusOK {
		t.Fatalf("second preset: %d", rec.Code)
	}
	if rec := printPresetRequest(t, "PUT", path, `{"name":"Other"}`, owner); rec.Code != http.StatusConflict {
		t.Fatalf("rename onto existing: %d", rec.Code)
	}

	if rec := printPresetRequest(t, "DELETE", path, "", owner); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := printPresetRequest(t, "DELETE", path, "", owner); rec.Code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

func TestPrintPresetValidationAndLimits(t *testing.T) {
	s, user := scheduledTestStore(t)
	previousStore := appStore
	appStore = s
	t.Cleanup(func() { appStore = previousStore })
	owner := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	cases := map[string]string{
		"missing name":    `{"settings":{}}`,
		"blank name":      `{"name":"   ","settings":{}}`,
		"long name":       `{"name":"` + strings.Repeat("长", printPresetMaxNameRunes+1) + `","settings":{}}`,
		"missing setting": `{"name":"a"}`,
		"array settings":  `{"name":"a","settings":[1]}`,
		"string settings": `{"name":"a","settings":"x"}`,
		"huge settings":   `{"name":"a","settings":{"k":"` + strings.Repeat("x", printPresetMaxSettingsBytes) + `"}}`,
	}
	for name, body := range cases {
		if rec := printPresetRequest(t, "POST", "/print-presets", body, owner); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"`+strings.Repeat("长", printPresetMaxNameRunes)+`","settings":{}}`, owner); rec.Code != http.StatusOK {
		t.Fatalf("64-rune name rejected: %d", rec.Code)
	}

	for i := 1; i < printPresetMaxPerUser; i++ {
		if rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"p`+strconv.Itoa(i)+`","settings":{}}`, owner); rec.Code != http.StatusOK {
			t.Fatalf("preset %d: %d", i, rec.Code)
		}
	}
	if rec := printPresetRequest(t, "POST", "/print-presets", `{"name":"overflow","settings":{}}`, owner); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit not enforced: %d", rec.Code)
	}

	guest := auth.Session{UserID: user.ID, Username: guestUsername, Role: store.RoleUser}
	if rec := printPresetRequest(t, "GET", "/print-presets", "", guest); rec.Code != http.StatusForbidden {
		t.Fatalf("guest allowed: %d", rec.Code)
	}
}

// 并发同名创建绕过预检查时，数据库 UNIQUE 约束的报错也要映射为 409 而不是 500。
func TestPrintPresetUniqueConstraintMapsToConflict(t *testing.T) {
	s, user := scheduledTestStore(t)
	err := s.WithTx(context.Background(), false, func(tx *sql.Tx) error {
		if _, err := store.CreatePrintPreset(context.Background(), tx, user.ID, "dup", "{}"); err != nil {
			return err
		}
		_, err := store.CreatePrintPreset(context.Background(), tx, user.ID, "dup", "{}")
		return err
	})
	if err == nil {
		t.Fatal("expected unique constraint error")
	}
	rec := httptest.NewRecorder()
	if !writePrintPresetTxError(rec, err, "fallback") || rec.Code != http.StatusConflict {
		t.Fatalf("got %d %s for %v", rec.Code, rec.Body, err)
	}
}
