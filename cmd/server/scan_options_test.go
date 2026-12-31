package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cups-web/internal/auth"
	"github.com/gorilla/mux"
)

// M1005 的 `scanimage -A` 样例,格式与真实输出一致:选项与默认值一行,说明在下一行。
const scanOptionsM1005Sample = `
All options specific to device ` + "`hpljm1005:libusb:001:003`" + `:
  Scan mode:
    --mode Gray|Color [Gray]
        Selects the scan mode (e.g., lineart, monochrome, or color).
    --resolution 75..600dpi (in steps of 1) [300]
        Sets the resolution of the scanned image.
    --brightness 1..11 [5]
        Controls the brightness of the acquired image.
    --contrast 1..11 [5]
        Controls the contrast of the acquired image.
`

// 任务书第五节第 1 条:M1005 样例解析出 brightness / contrast 两项 range,
// mode 的 values 正确(只有 Gray、Color,不含 Lineart)。
func TestParseScanOptionsM1005BrightnessContrast(t *testing.T) {
	opts := parseScanOptions(scanOptionsM1005Sample)

	mode, ok := opts["mode"]
	if !ok || mode.Type != "list" {
		t.Fatalf("mode = %+v, want list", mode)
	}
	if !slices.Equal(mode.Values, []string{"Gray", "Color"}) {
		t.Fatalf("mode.Values = %q, want [Gray Color]", mode.Values)
	}
	if mode.Default != "Gray" {
		t.Fatalf("mode.Default = %q, want Gray", mode.Default)
	}

	for _, name := range []string{"brightness", "contrast"} {
		opt, ok := opts[name]
		if !ok {
			t.Fatalf("缺少 %s 选项", name)
		}
		if opt.Type != "range" || opt.Min != "1" || opt.Max != "11" || opt.Default != "5" {
			t.Fatalf("%s = %+v, want range 1..11 default 5", name, opt)
		}
	}

	res := opts["resolution"]
	if res.Type != "range" || res.Min != "75" || res.Max != "600" || res.Unit != "dpi" || res.Step != "1" || res.Default != "300" {
		t.Fatalf("resolution = %+v", res)
	}
}

// 任务书第五节第 2 条:设备只报 Gray|Color 时提交 Lineart → 400,
// 消息里列出可选值。
func TestScanCreateJobRejectsUnsupportedMode(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	do := newScanJobHTTPTest(t, f)

	code, data := do("POST", "/api/scan/jobs",
		`{"device":"fake:flatbed","mode":"Lineart","resolution":"200","source":"Flatbed","format":"png"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("不支持的模式应 400, 得 %d: %s", code, data)
	}
	var resp struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Error, "当前设备不支持扫描模式 Lineart") ||
		!strings.Contains(resp.Error, "可选") ||
		!strings.Contains(resp.Error, "Gray") ||
		!strings.Contains(resp.Error, "Color") {
		t.Fatalf("错误消息应列出可选值: %q", resp.Error)
	}
}

// 任务书第五节第 3 条:设备选项探测失败时提交 Gray → 仍按白名单放行。
func TestScanCreateJobFallsBackToWhitelistWhenOptionsProbeFails(t *testing.T) {
	f := newFakeScanTools(t)
	f.failOptions(t)
	do := newScanJobHTTPTest(t, f)

	code, data := do("POST", "/api/scan/jobs",
		`{"device":"fake:flatbed","mode":"Gray","resolution":"200","source":"Flatbed","format":"png"}`)
	if code != http.StatusAccepted {
		t.Fatalf("探测失败时 Gray 应仍按白名单放行, 得 %d: %s", code, data)
	}
	var created struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(data, &created); err != nil {
		t.Fatal(err)
	}
	var view struct {
		Status    string `json:"status"`
		Token     string `json:"token"`
		PageCount int    `json:"pageCount"`
	}
	waitHTTP(t, do, "/api/scan/jobs/"+created.JobID, scanStatusSucceeded, &view)
}

// 任务书第五节第 4 条:brightness 越界 → 400;不传时 scanimage 参数里没有
// --brightness。同时在同一条任务里验证有效值能透传、等于默认值时不追加。
func TestScanCreateJobBrightnessValidationAndArgs(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	do := newScanJobHTTPTest(t, f)

	code, data := do("POST", "/api/scan/jobs",
		`{"device":"fake:flatbed","mode":"Color","resolution":"200","source":"Flatbed","format":"png","brightness":99}`)
	if code != http.StatusBadRequest {
		t.Fatalf("brightness 越界应 400, 得 %d: %s", code, data)
	}
	if !strings.Contains(string(data), "亮度") || !strings.Contains(string(data), "1..11") {
		t.Fatalf("越界错误消息不明确: %s", data)
	}

	submitAndWait := func(t *testing.T, body string) {
		t.Helper()
		code, data := do("POST", "/api/scan/jobs", body)
		if code != http.StatusAccepted {
			t.Fatalf("提交失败 %d: %s", code, data)
		}
		var created struct {
			JobID string `json:"jobId"`
		}
		if err := json.Unmarshal(data, &created); err != nil {
			t.Fatal(err)
		}
		var view struct {
			Status    string `json:"status"`
			Token     string `json:"token"`
			PageCount int    `json:"pageCount"`
		}
		waitHTTP(t, do, "/api/scan/jobs/"+created.JobID, scanStatusSucceeded, &view)
	}

	// 不传调节项:scanimage 参数里不应出现 --brightness / --contrast。
	before := len(f.calls(t))
	submitAndWait(t, `{"device":"fake:flatbed","mode":"Color","resolution":"200","source":"Flatbed","format":"png"}`)
	added := f.calls(t)[before:]
	if strings.Contains(added, "--brightness") || strings.Contains(added, "--contrast") {
		t.Fatalf("未传调节项时不应追加参数: %s", added)
	}

	// 传有效值:两个参数都应透传到 scanimage。
	before = len(f.calls(t))
	submitAndWait(t, `{"device":"fake:flatbed","mode":"Color","resolution":"200","source":"Flatbed","format":"png","brightness":7,"contrast":3}`)
	added = f.calls(t)[before:]
	if !strings.Contains(added, "--brightness 7") || !strings.Contains(added, "--contrast 3") {
		t.Fatalf("有效调节值应透传: %s", added)
	}

	// 传设备默认值:不追加参数。
	before = len(f.calls(t))
	submitAndWait(t, `{"device":"fake:flatbed","mode":"Color","resolution":"200","source":"Flatbed","format":"png","brightness":5,"contrast":5}`)
	added = f.calls(t)[before:]
	if strings.Contains(added, "--brightness") || strings.Contains(added, "--contrast") {
		t.Fatalf("等于设备默认值时不应追加参数: %s", added)
	}
}

// 任务书第五节第 5 条:mode=Lineart 且传了 contrast → 参数里没有 --contrast。
func TestRunScanimageLineartOmitsContrast(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	out := filepath.Join(f.dir, "lineart.png")
	brightness, contrast := 7, 3

	if err := runScanimage(t.Context(), &scanBuffer{}, "fake:flatbed", "Lineart", 200, "Flatbed", "png", out,
		scanTuning{Brightness: &brightness, Contrast: &contrast}); err != nil {
		t.Fatal(err)
	}
	calls := f.calls(t)
	if strings.Contains(calls, "--contrast") {
		t.Fatalf("Lineart 不应传 --contrast: %s", calls)
	}
	if !strings.Contains(calls, "--brightness 7") {
		t.Fatalf("Lineart 仍应保留 --brightness: %s", calls)
	}
	if !strings.Contains(calls, "--mode Lineart") {
		t.Fatalf("未传 Lineart 模式: %s", calls)
	}
}

// 任务书第五节第 6 条:agentPage 两个新字段为空时,序列化结果不含这两个 key,
// 且能被旧 agent 的 DisallowUnknownFields 解码。
func TestAgentPageOmitsEmptyTuning(t *testing.T) {
	empty, err := json.Marshal(agentPage{Device: "fake:flatbed", Mode: "Color", DPI: 200, Source: "", Format: "png"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(empty), "brightness") || strings.Contains(string(empty), "contrast") {
		t.Fatalf("空调节项不应出现在 JSON: %s", empty)
	}
	var legacy struct {
		Device string
		Mode   string
		DPI    int
		Source string
		Format string
	}
	decoder := json.NewDecoder(bytes.NewReader(empty))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&legacy); err != nil {
		t.Fatalf("旧 agent 应能解码空调节项的 agentPage: %v (%s)", err, empty)
	}

	brightness, contrast := 7, 3
	filled, err := json.Marshal(agentPage{Device: "fake:flatbed", Mode: "Color", DPI: 200, Source: "", Format: "png",
		Brightness: &brightness, Contrast: &contrast})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(filled), `"brightness":7`) || !strings.Contains(string(filled), `"contrast":3`) {
		t.Fatalf("非空调节项应序列化: %s", filled)
	}
}

// 补充分支:白名单回退、设备枚举校验、默认值归一化、探测失败时带调节值明确 400。
func TestValidateScanModeAndResolveTuning(t *testing.T) {
	opts := parseScanOptions(scanOptionsM1005Sample)

	if err := validateScanMode("Gray", opts); err != nil {
		t.Fatalf("Gray 应通过: %v", err)
	}
	if err := validateScanMode("Lineart", opts); err == nil || !strings.Contains(err.Error(), "可选") {
		t.Fatalf("Lineart 应被设备枚举拒绝: %v", err)
	}
	if err := validateScanMode("Gray;rm", opts); err == nil {
		t.Fatal("非法字符应被拒绝")
	}
	if err := validateScanMode("Lineart", nil); err != nil {
		t.Fatalf("探测失败时白名单应放行 Lineart: %v", err)
	}
	if err := validateScanMode("Bogus", nil); err == nil {
		t.Fatal("探测失败时白名单应拒绝未知模式")
	}

	brightness, contrast := 7, 3
	tuning, err := resolveScanTuning("Color", &brightness, &contrast, opts)
	if err != nil || tuning.Brightness == nil || *tuning.Brightness != 7 || tuning.Contrast == nil || *tuning.Contrast != 3 {
		t.Fatalf("有效调节值应保留: %+v err=%v", tuning, err)
	}
	defaultBrightness, defaultContrast := 5, 5
	tuning, err = resolveScanTuning("Color", &defaultBrightness, &defaultContrast, opts)
	if err != nil || tuning.Brightness != nil || tuning.Contrast != nil {
		t.Fatalf("等于默认值时应不追加: %+v err=%v", tuning, err)
	}
	lineartContrast := 3
	tuning, err = resolveScanTuning("Lineart", nil, &lineartContrast, opts)
	if err != nil || tuning.Contrast != nil {
		t.Fatalf("Lineart 应忽略对比度: %+v err=%v", tuning, err)
	}
	outOfRange := 0
	if _, err := resolveScanTuning("Color", &outOfRange, nil, opts); err == nil {
		t.Fatal("超出范围的亮度应报错")
	}
	if _, err := resolveScanTuning("Color", &brightness, nil, nil); err == nil {
		t.Fatal("探测失败时带亮度应明确报错")
	}
	if tuning, err := resolveScanTuning("Gray", nil, nil, nil); err != nil || tuning.Brightness != nil || tuning.Contrast != nil {
		t.Fatalf("探测失败但不带调节值应正常: %+v err=%v", tuning, err)
	}
}

// 补充分支:逐页确认路径也透传亮度/对比度,与普通 pipeline 一致。
func TestManualScanPipelineReceivesTuning(t *testing.T) {
	requireNativeDocumentPreparation(t)
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	out := filepath.Join(f.dir, "manual-tuning.pdf")

	job := &scanJob{
		id: "tuning-job", logBuf: &scanBuffer{}, status: scanStatusRunning,
		manualPages: true, token: "init", confirmCh: make(chan string, 1),
	}
	brightness, contrast := 7, 3
	done := make(chan error, 1)
	go func() {
		_, err := runManualScanPipeline(context.Background(), job, "fake:flatbed", "Color", 200, "Flatbed", 1, out,
			scanTuning{Brightness: &brightness, Contrast: &contrast})
		done <- err
	}()

	waitStatus(t, job, scanStatusAwaiting)
	sendCmd(t, job, "finish")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	calls := f.calls(t)
	if !strings.Contains(calls, "--brightness 7") || !strings.Contains(calls, "--contrast 3") {
		t.Fatalf("逐页路径应透传调节参数: %s", calls)
	}
}

// 只挂扫描提交/查询路由的测试环境,假 scanimage 与 store 都按现有测试写法。
func newScanJobHTTPTest(t *testing.T, fake *fakeScanTools) func(method, path, body string) (int, []byte) {
	t.Helper()
	s, user := scheduledTestStore(t)
	prevStore := appStore
	appStore = s
	t.Cleanup(func() { appStore = prevStore })

	prevScanDir := scanDir
	testScanDir := filepath.Join(fake.dir, "scans")
	if err := os.MkdirAll(testScanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scanDir = testScanDir
	t.Cleanup(func() { scanDir = prevScanDir })

	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: 0}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })

	// 确保走本机假 scanimage,不连 CUPS agent。
	t.Setenv("CUPS_WEB_DEPLOYMENT", "")
	t.Setenv("CUPS_AGENT", "")

	r := mux.NewRouter()
	r.HandleFunc("/api/scan/jobs", scanCreateJobHandler).Methods("POST")
	r.HandleFunc("/api/scan/jobs/{id:[A-Za-z0-9]+}", scanGetJobHandler).Methods("GET")

	sess := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}
	return func(method, path, body string) (int, []byte) {
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithSession(req.Context(), sess))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
}
