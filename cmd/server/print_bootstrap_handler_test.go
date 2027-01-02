//go:build !cups_agent

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	goipp "github.com/OpenPrinting/goipp"

	"cups-web/internal/auth"
	"cups-web/internal/ipp"
	"cups-web/internal/store"
)

func printBootstrapTestStore(t *testing.T) (*store.Store, store.User, store.PrintPreset) {
	t.Helper()
	s, user := scheduledTestStore(t)
	previous := appStore
	appStore = s
	t.Cleanup(func() { appStore = previous })

	ctx := context.Background()
	var admin store.User
	var preset store.PrintPreset
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		var err error
		admin, err = store.CreateUser(ctx, tx, store.CreateUserInput{
			Username: "admin", PasswordHash: "unused", Role: store.RoleAdmin,
		})
		if err != nil {
			return err
		}
		preset, err = store.CreatePrintPreset(ctx, tx, admin.ID, "A4 双面", `{"copies":1}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return s, user, preset
}

func cupsPrinterListPayload(t *testing.T) []byte {
	t.Helper()
	msg := goipp.NewResponse(goipp.DefaultVersion, goipp.Status(goipp.StatusOk), 1)
	msg.Groups = goipp.Groups{
		{Tag: goipp.TagOperationGroup, Attrs: goipp.Attributes{
			goipp.MakeAttribute("attributes-charset", goipp.TagCharset, goipp.String("utf-8")),
		}},
		{Tag: goipp.TagPrinterGroup, Attrs: goipp.Attributes{
			goipp.MakeAttribute("printer-name", goipp.TagName, goipp.String("HP_1020")),
			goipp.MakeAttribute("printer-info", goipp.TagText, goipp.String("三楼财务室")),
		}},
	}
	payload, err := msg.EncodeBytes()
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func cupsPrinterInfoPayload(t *testing.T) []byte {
	t.Helper()
	msg := goipp.NewResponse(goipp.DefaultVersion, goipp.Status(goipp.StatusOk), 1)
	msg.Groups = goipp.Groups{
		{Tag: goipp.TagOperationGroup, Attrs: goipp.Attributes{
			goipp.MakeAttribute("attributes-charset", goipp.TagCharset, goipp.String("utf-8")),
		}},
		{Tag: goipp.TagPrinterGroup, Attrs: goipp.Attributes{
			goipp.MakeAttribute("printer-name", goipp.TagName, goipp.String("HP_1020")),
			goipp.MakeAttribute("printer-state", goipp.TagEnum, goipp.Integer(3)),
			goipp.MakeAttribute("queued-job-count", goipp.TagInteger, goipp.Integer(0)),
			goipp.MakeAttribute("media-source-supported", goipp.TagKeyword, goipp.String("tray-1")),
		}},
	}
	payload, err := msg.EncodeBytes()
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// fakeCUPS 模拟 CUPS："/" 响应 CUPS-Get-Printers，/printers/<name> 响应
// Get-Printer-Attributes，并记录打印机状态查询次数用于断言没有发生额外请求。
type fakeCUPS struct {
	server              *httptest.Server
	printerInfoRequests atomic.Int32
}

func newFakeCUPS(t *testing.T) *fakeCUPS {
	t.Helper()
	listPayload := cupsPrinterListPayload(t)
	infoPayload := cupsPrinterInfoPayload(t)
	fake := &fakeCUPS{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", goipp.ContentType)
			_, _ = w.Write(listPayload)
		case "/printers/HP_1020":
			fake.printerInfoRequests.Add(1)
			w.Header().Set("Content-Type", goipp.ContentType)
			_, _ = w.Write(infoPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fake.server.Close)
	t.Setenv("CUPS_SOCKET_PATH", "")
	t.Setenv("CUPS_HOST", strings.TrimPrefix(fake.server.URL, "http://"))
	return fake
}

func (f *fakeCUPS) printerURI() string {
	return f.server.URL + "/printers/HP_1020"
}

// printerList 构造与主程序同类型的缓存实例，加载函数使用 fake CUPS 的地址，
// 验证首屏聚合确实走 printerListCache 而不是另起一套列表查询。
func (f *fakeCUPS) printerList() *printerListCache {
	host := strings.TrimPrefix(f.server.URL, "http://")
	return &printerListCache{load: func() ([]ipp.Printer, error) {
		return ipp.ListPrinters(host)
	}}
}

func bootstrapRequest(session auth.Session, uri string) *http.Request {
	path := "/api/print/bootstrap"
	if uri != "" {
		path += "?uri=" + url.QueryEscape(uri)
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return req.WithContext(auth.WithSession(req.Context(), session))
}

type printBootstrapTestResponse struct {
	Printers      []ipp.Printer             `json:"printers"`
	DefaultPreset *printPresetResponse      `json:"defaultPreset"`
	Presets       []userPrintPresetResponse `json:"presets"`
	PrinterInfo   *ipp.PrinterInfo          `json:"printerInfo"`
}

func TestPrintBootstrapHandlerNormal(t *testing.T) {
	s, user, adminPreset := printBootstrapTestStore(t)
	ctx := context.Background()
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		return store.SetSettingInt(ctx, tx, settingPrintDefaultPresetID, adminPreset.ID)
	}); err != nil {
		t.Fatal(err)
	}
	var userPreset store.PrintPreset
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		var err error
		userPreset, err = store.CreatePrintPreset(ctx, tx, user.ID, "Mine", `{"copies":2}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	cups := newFakeCUPS(t)
	session := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	rec := httptest.NewRecorder()
	printBootstrapHandler(cups.printerList())(rec, bootstrapRequest(session, cups.printerURI()))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}

	var resp printBootstrapTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Printers) != 1 || resp.Printers[0].Name != "HP_1020" || resp.Printers[0].URI != cups.printerURI() {
		t.Fatalf("printers=%+v", resp.Printers)
	}
	if resp.DefaultPreset == nil || resp.DefaultPreset.ID != adminPreset.ID || resp.DefaultPreset.Name != "A4 双面" {
		t.Fatalf("defaultPreset=%+v", resp.DefaultPreset)
	}
	if len(resp.Presets) != 1 || resp.Presets[0].ID != userPreset.ID || resp.Presets[0].Name != "Mine" {
		t.Fatalf("presets=%+v", resp.Presets)
	}
	if resp.Presets[0].IsDefault {
		t.Fatalf("presets[0].isDefault=%v, want false", resp.Presets[0].IsDefault)
	}
	if resp.PrinterInfo == nil || resp.PrinterInfo.Name != "HP_1020" || resp.PrinterInfo.State != "idle" {
		t.Fatalf("printerInfo=%+v", resp.PrinterInfo)
	}
	if got := cups.printerInfoRequests.Load(); got != 1 {
		t.Fatalf("printer info requests=%d, want 1", got)
	}
}

// 上游新增「我的默认预置」后，聚合接口的 presets 必须原样带回 isDefault，
// 前端才能从 bootstrap 结果里直接得到个人默认预置。
func TestPrintBootstrapHandlerPreservesPersonalDefault(t *testing.T) {
	s, user, _ := printBootstrapTestStore(t)
	ctx := context.Background()
	var mine store.PrintPreset
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		var err error
		mine, err = store.CreatePrintPreset(ctx, tx, user.ID, "Mine", `{"copies":2}`)
		if err != nil {
			return err
		}
		_, err = store.SetPrintPresetDefault(ctx, tx, mine.ID, user.ID, true)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	cups := newFakeCUPS(t)
	session := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	rec := httptest.NewRecorder()
	printBootstrapHandler(cups.printerList())(rec, bootstrapRequest(session, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	var resp printBootstrapTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Presets) != 1 || resp.Presets[0].ID != mine.ID || !resp.Presets[0].IsDefault {
		t.Fatalf("presets=%+v", resp.Presets)
	}
}

func TestPrintBootstrapHandlerEmptyAndUnknownURI(t *testing.T) {
	s, user, _ := printBootstrapTestStore(t)
	ctx := context.Background()
	if err := s.WithTx(ctx, false, func(tx *sql.Tx) error {
		_, err := store.CreatePrintPreset(ctx, tx, user.ID, "Mine", `{"copies":2}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	cups := newFakeCUPS(t)
	session := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	for _, tc := range []struct {
		name string
		uri  string
	}{
		{name: "empty uri", uri: ""},
		{name: "unknown uri", uri: "http://127.0.0.1:1/printers/evil"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			printBootstrapHandler(cups.printerList())(rec, bootstrapRequest(session, tc.uri))
			if rec.Code != http.StatusOK {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			var resp printBootstrapTestResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if len(resp.Printers) != 1 {
				t.Fatalf("printers=%+v", resp.Printers)
			}
			if resp.PrinterInfo != nil {
				t.Fatalf("printerInfo should be null, got %+v", resp.PrinterInfo)
			}
			if resp.DefaultPreset != nil {
				t.Fatalf("unset default should be null, got %+v", resp.DefaultPreset)
			}
			if len(resp.Presets) != 1 {
				t.Fatalf("presets=%+v", resp.Presets)
			}
		})
	}
	if got := cups.printerInfoRequests.Load(); got != 0 {
		t.Fatalf("printer info requests=%d, want 0 for empty/unknown uri", got)
	}
}

func TestPrintBootstrapHandlerGuestPresetsUnavailable(t *testing.T) {
	_, user, _ := printBootstrapTestStore(t)
	cups := newFakeCUPS(t)
	guest := auth.Session{UserID: user.ID, Username: guestUsername, Role: store.RoleUser}
	rec := httptest.NewRecorder()
	printBootstrapHandler(cups.printerList())(rec, bootstrapRequest(guest, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["presets"]) != "null" {
		t.Fatalf("guest presets=%s, want null", raw["presets"])
	}
	var printers []ipp.Printer
	if err := json.Unmarshal(raw["printers"], &printers); err != nil || len(printers) != 1 {
		t.Fatalf("printers=%s err=%v", raw["printers"], err)
	}
}

func TestPrintBootstrapHandlerPrintersFailure(t *testing.T) {
	printBootstrapTestStore(t)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(failing.Close)
	t.Setenv("CUPS_SOCKET_PATH", "")
	host := strings.TrimPrefix(failing.URL, "http://")
	cache := &printerListCache{load: func() ([]ipp.Printer, error) {
		return ipp.ListPrinters(host)
	}}

	rec := httptest.NewRecorder()
	printBootstrapHandler(cache)(rec, bootstrapRequest(auth.Session{UserID: 1, Username: "alice", Role: store.RoleUser}, ""))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "failed to list printers") {
		t.Fatalf("body=%s", rec.Body)
	}
}

func TestPublicSettingsIncludesVersionAndAuthConfig(t *testing.T) {
	t.Setenv("CUPS_AGENT", "")
	preprocessTestStore(t, "", 0)
	rec := httptest.NewRecorder()
	publicSettingsHandler(rec, httptest.NewRequest(http.MethodGet, "/api/public-settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	var got struct {
		Version    string         `json:"version"`
		AuthConfig map[string]any `json:"authConfig"`
		CustomCSS  string         `json:"customCss"`
		GuestMode  bool           `json:"guestMode"`
		Preprocess bool           `json:"preprocessAvailable"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != Version {
		t.Fatalf("version=%q, want %q", got.Version, Version)
	}
	if got.AuthConfig == nil {
		t.Fatal("authConfig missing")
	}

	direct := httptest.NewRecorder()
	AuthConfigHandler(direct, httptest.NewRequest(http.MethodGet, "/api/auth/config", nil))
	var want map[string]any
	if err := json.Unmarshal(direct.Body.Bytes(), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.AuthConfig, want) {
		t.Fatalf("authConfig=%v, want %v", got.AuthConfig, want)
	}
}
