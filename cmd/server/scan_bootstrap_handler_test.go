package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"cups-web/internal/auth"
	"cups-web/internal/store"
)

const scanBootstrapOptionsFixture = `
  --mode Color|Gray [Color]
  --resolution 150|300 [300]
  --source Flatbed|ADF [Flatbed]
  --format png|jpeg|pdf [png]
`

type scanBootstrapTestEnv struct {
	fake    *fakeScanTools
	db      *store.Store
	user    store.User
	session auth.Session
}

func newScanBootstrapTestEnv(t *testing.T) *scanBootstrapTestEnv {
	t.Helper()
	fake := newFakeScanTools(t)
	fake.setOptions(t, scanBootstrapOptionsFixture)
	useLocalScanEnv(t)

	// 关闭设备清单缓存（SCAN_DEVICES_CACHE_TTL<=0 的等价设置），让设备读取与
	// 选项校验都同步走假 scanimage，断言稳定且没有后台 goroutine。
	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: 0}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })

	db, user := scheduledTestStore(t)
	prevStore := appStore
	appStore = db
	t.Cleanup(func() { appStore = prevStore })

	return &scanBootstrapTestEnv{
		fake:    fake,
		db:      db,
		user:    user,
		session: auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role},
	}
}

func insertBootstrapScanRecord(t *testing.T, db *store.Store, user store.User, filename string) int64 {
	t.Helper()
	var id int64
	err := db.WithTx(context.Background(), false, func(tx *sql.Tx) error {
		var err error
		id, err = store.InsertScanRecord(context.Background(), tx, &store.ScanRecord{
			UserID:     user.ID,
			Device:     "fake:flatbed",
			Mode:       "Color",
			Resolution: 300,
			Source:     "Flatbed",
			Format:     "pdf",
			Filename:   filename,
			StoredPath: filename,
			SizeBytes:  42,
			Pages:      1,
			Status:     scanStatusSucceeded,
			CreatedAt:  "2027-01-01T00:00:00Z",
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func addBootstrapScanJob(t *testing.T, job *scanJob) {
	t.Helper()
	if job.logBuf == nil {
		job.logBuf = &scanBuffer{}
	}
	if job.startedAt.IsZero() {
		job.startedAt = time.Now()
	}
	scanJobsMu.Lock()
	scanJobs[job.id] = job
	scanJobsMu.Unlock()
	t.Cleanup(func() {
		scanJobsMu.Lock()
		delete(scanJobs, job.id)
		scanJobsMu.Unlock()
	})
}

func doScanBootstrap(t *testing.T, target string, sess auth.Session) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(auth.WithSession(req.Context(), sess))
	rec := httptest.NewRecorder()
	scanBootstrapHandler(rec, req)
	return rec
}

type scanBootstrapTestResponse struct {
	Devices   []ScanDevice           `json:"devices"`
	Records   []scanRecordResponse   `json:"records"`
	Options   *map[string]ScanOption `json:"options"`
	ActiveJob *scanJobView           `json:"activeJob"`
}

func decodeScanBootstrapResponse(t *testing.T, rec *httptest.ResponseRecorder) scanBootstrapTestResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap 应返回 200，实得 %d: %s", rec.Code, rec.Body.String())
	}
	var body scanBootstrapTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析 bootstrap 响应失败: %v: %s", err, rec.Body.String())
	}
	return body
}

func TestScanBootstrapFirstScreenPayload(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
	insertBootstrapScanRecord(t, env.db, env.user, "first.pdf")

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap", env.session))
	if len(body.Devices) != 1 || body.Devices[0].Name != "fake:flatbed" {
		t.Fatalf("devices 应只包含 fake:flatbed，实得 %+v", body.Devices)
	}
	if len(body.Records) != 1 || body.Records[0].Filename != "first.pdf" {
		t.Fatalf("records 应包含 first.pdf，实得 %+v", body.Records)
	}
	if body.Options == nil {
		t.Fatal("有设备时 options 不应为 null")
	}
	opts := *body.Options
	if got := opts["mode"].Values; !slices.Equal(got, []string{"Color", "Gray"}) {
		t.Fatalf("mode 选项应为 Color/Gray，实得 %v", got)
	}
	if got := opts["source"].Default; got != "Flatbed" {
		t.Fatalf("source 默认值应为 Flatbed，实得 %q", got)
	}
	if body.ActiveJob != nil {
		t.Fatalf("未传 resume 时 activeJob 应为 null，实得 %+v", body.ActiveJob)
	}
	if got := countScanimageInvocations(t, env.fake, "-A"); got != 1 {
		t.Fatalf("只应探测默认设备的选项，-A 次数应为 1，实得 %d: %s", got, env.fake.calls(t))
	}
}

func TestScanBootstrapEmptyResumeReturnsNullActiveJob(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
	addBootstrapScanJob(t, &scanJob{
		id: "activeNoResume1", userID: env.user.ID, device: "fake:flatbed", status: scanStatusRunning,
	})

	for _, target := range []string{"/api/scan/bootstrap", "/api/scan/bootstrap?resume="} {
		body := decodeScanBootstrapResponse(t, doScanBootstrap(t, target, env.session))
		if body.ActiveJob != nil {
			t.Fatalf("%s 不应返回 activeJob，实得 %+v", target, body.ActiveJob)
		}
	}
}

func TestScanBootstrapResumeReturnsActiveJob(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))

	for i, status := range []string{scanStatusRunning, scanStatusAwaiting, scanStatusFinalizing} {
		id := fmt.Sprintf("activeResumeJob%d", i+1)
		addBootstrapScanJob(t, &scanJob{
			id: id, userID: env.user.ID, device: "fake:flatbed", mode: "Color",
			resolution: 300, format: "pdf", status: status, pageCount: 2,
		})
		body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap?resume="+id, env.session))
		if body.ActiveJob == nil {
			t.Fatalf("活动任务 %s 应返回 activeJob", status)
		}
		if body.ActiveJob.ID != id || body.ActiveJob.Status != status || body.ActiveJob.PageCount != 2 {
			t.Fatalf("activeJob 视图不对（%s）: %+v", status, body.ActiveJob)
		}
	}
}

func TestScanBootstrapResumeIgnoresFinishedJobs(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))

	for i, status := range []string{scanStatusSucceeded, scanStatusFailed, scanStatusCancelled} {
		id := fmt.Sprintf("finishedResumeJob%d", i+1)
		addBootstrapScanJob(t, &scanJob{
			id: id, userID: env.user.ID, device: "fake:flatbed", status: status,
			finishedAt: time.Now(),
		})
		body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap?resume="+id, env.session))
		if body.ActiveJob != nil {
			t.Fatalf("已结束任务 %s 不应返回 activeJob，实得 %+v", status, body.ActiveJob)
		}
	}

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap?resume=missingJob1", env.session))
	if body.ActiveJob != nil {
		t.Fatalf("不存在的 resume 不应返回 activeJob，实得 %+v", body.ActiveJob)
	}
}

func TestScanBootstrapWithoutDevicesReturnsNullOptions(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, "No scanners were identified.\n")
	insertBootstrapScanRecord(t, env.db, env.user, "history.pdf")

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap", env.session))
	if body.Devices == nil {
		t.Fatal("devices 应为空数组而不是 null")
	}
	if len(body.Devices) != 0 {
		t.Fatalf("无设备时 devices 应为空，实得 %+v", body.Devices)
	}
	if body.Options != nil {
		t.Fatalf("无设备时 options 应为 null，实得 %+v", *body.Options)
	}
	if len(body.Records) != 1 || body.Records[0].Filename != "history.pdf" {
		t.Fatalf("无设备时 records 仍应返回，实得 %+v", body.Records)
	}
	if got := countScanimageInvocations(t, env.fake, "-A"); got != 0 {
		t.Fatalf("无设备时不应探测选项，-A 次数应为 0，实得 %d: %s", got, env.fake.calls(t))
	}
}

func TestScanBootstrapResumeRespectsJobOwnership(t *testing.T) {
	env := newScanBootstrapTestEnv(t)
	env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
	addBootstrapScanJob(t, &scanJob{
		id: "otherUsersActiveJob", userID: env.user.ID + 100,
		device: "fake:flatbed", status: scanStatusRunning,
	})

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap?resume=otherUsersActiveJob", env.session))
	if body.ActiveJob != nil {
		t.Fatalf("非管理员不应看到其他用户的任务，实得 %+v", body.ActiveJob)
	}

	admin := auth.Session{UserID: env.user.ID + 999, Username: "admin", Role: store.RoleAdmin}
	adminBody := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap?resume=otherUsersActiveJob", admin))
	if adminBody.ActiveJob == nil || adminBody.ActiveJob.ID != "otherUsersActiveJob" {
		t.Fatalf("管理员应能查看该任务，实得 %+v", adminBody.ActiveJob)
	}
}

func assertSameScanErrorResponse(t *testing.T, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Fatalf("状态码应与原接口一致：got %d want %d\ngot: %s", got.Code, want.Code, got.Body.String())
	}
	if got.Body.String() != want.Body.String() {
		t.Fatalf("错误响应应与原接口一致：\ngot:  %s\nwant: %s", got.Body.String(), want.Body.String())
	}
}

func TestScanBootstrapSubItemErrorsMatchOriginalHandlers(t *testing.T) {
	t.Run("devices", func(t *testing.T) {
		env := newScanBootstrapTestEnv(t)
		env.fake.failScanimageList(t)

		devReq := httptest.NewRequest(http.MethodGet, "/api/scan/devices", nil)
		devRec := httptest.NewRecorder()
		scanListDevicesHandler(devRec, devReq)

		bootRec := doScanBootstrap(t, "/api/scan/bootstrap", env.session)
		assertSameScanErrorResponse(t, bootRec, devRec)
	})
	t.Run("options", func(t *testing.T) {
		env := newScanBootstrapTestEnv(t)
		env.fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
		env.fake.failOptions(t)

		optReq := httptest.NewRequest(http.MethodGet, "/api/scan/options?device=fake:flatbed", nil)
		optRec := httptest.NewRecorder()
		scanListOptionsHandler(optRec, optReq)

		bootRec := doScanBootstrap(t, "/api/scan/bootstrap", env.session)
		assertSameScanErrorResponse(t, bootRec, optRec)
	})
}

// 路由由 main.go 用 deploymentFeature(..., "scan") 包装；这里验证功能未启用时
// 行为与其他扫描接口一致（由 deploymentFeature 直接拒绝，不执行设备发现）。
func TestScanBootstrapBehindDeploymentFeature(t *testing.T) {
	f := newFakeScanTools(t)
	t.Setenv("CUPS_WEB_DEPLOYMENT", "fnos-web")
	t.Setenv("CUPS_AGENT", "")
	req := httptest.NewRequest(http.MethodGet, "/api/scan/bootstrap", nil)
	rec := httptest.NewRecorder()
	deploymentFeature(scanBootstrapHandler, "scan")(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("扫描功能未启用时应按 deploymentFeature 返回 501，实得 %d: %s", rec.Code, rec.Body.String())
	}
	if got := countScanimageInvocations(t, f, "-L"); got != 0 {
		t.Fatalf("功能未启用时不应执行设备发现，-L 次数应为 0，实得 %d", got)
	}
}

// 默认设备规则必须和前端 applyScanDevices 一致，否则 #173 按可用性分组后
// 首屏选中的设备与随 bootstrap 返回的 options 对不上，会多一次 options 请求。
func TestScanBootstrapDefaultDeviceMatchesFrontendSelection(t *testing.T) {
	cases := []struct {
		name    string
		devices []ScanDevice
		want    string
	}{
		{name: "no devices", devices: nil, want: ""},
		{
			name: "prefer available",
			devices: []ScanDevice{
				{Name: "A", Status: scanDeviceStatusUnavailable},
				{Name: "B", Status: scanDeviceStatusUnknown},
				{Name: "C", Status: scanDeviceStatusAvailable},
			},
			want: "C",
		},
		{
			name: "fall back to first non-unavailable",
			devices: []ScanDevice{
				{Name: "A", Status: scanDeviceStatusUnavailable},
				{Name: "B", Status: scanDeviceStatusChecking},
				{Name: "C", Status: scanDeviceStatusUnknown},
			},
			want: "B",
		},
		{
			name: "all unavailable keeps first",
			devices: []ScanDevice{
				{Name: "A", Status: scanDeviceStatusUnavailable},
				{Name: "B", Status: scanDeviceStatusUnavailable},
			},
			want: "A",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultScanBootstrapDevice(tc.devices); got != tc.want {
				t.Fatalf("默认设备应为 %q，实得 %q", tc.want, got)
			}
		})
	}
}

// 集成验证：#173 的可用性检查把第一台设备判为不可用、第二台判为可用时，
// bootstrap 的 options 必须探测前端会默认选中的那台可用设备。
func TestScanBootstrapOptionsUseAvailableDefaultDevice(t *testing.T) {
	fake := newFakeScanTools(t)
	fake.setOptions(t, scanBootstrapOptionsFixture)
	useLocalScanEnv(t)

	clock := newAvailabilityTestClock()
	cache := newAvailabilityCache(t, clock)
	fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed", "fake:feeder"))
	fake.failCheckDevices(t, "fake:flatbed")

	seedAvailabilityDevices(t, cache)
	// 清单就绪后触发一轮可用性检查（#173），再等后台任务结束。
	triggerDeviceCheckRound(t, cache)
	devices := cache.snapshot()
	if len(devices) != 2 ||
		devices[0].Status != scanDeviceStatusUnavailable ||
		devices[1].Status != scanDeviceStatusAvailable {
		t.Fatalf("可用性检查结果不符合预期: %+v", devices)
	}

	db, user := scheduledTestStore(t)
	prevStore := appStore
	appStore = db
	t.Cleanup(func() { appStore = prevStore })
	sess := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap", sess))
	if len(body.Devices) != 2 || body.Devices[0].Name != "fake:flatbed" || body.Devices[1].Name != "fake:feeder" {
		t.Fatalf("devices 应保留清单顺序与状态，实得 %+v", body.Devices)
	}
	if body.Devices[0].Status != scanDeviceStatusUnavailable || body.Devices[1].Status != scanDeviceStatusAvailable {
		t.Fatalf("devices 应带上 #173 的可用性状态，实得 %+v", body.Devices)
	}
	if body.Options == nil {
		t.Fatal("有设备时 options 不应为 null")
	}
	calls := fake.calls(t)
	if got := strings.Count(calls, "scanimage -A -d fake:flatbed"); got != 1 {
		t.Fatalf("不可用设备只应被可用性检查探测一次，-A 次数应为 1，实得 %d: %s", got, calls)
	}
	if got := strings.Count(calls, "scanimage -A -d fake:feeder"); got != 2 {
		t.Fatalf("可用设备应被可用性检查与 options 各探测一次，-A 次数应为 2，实得 %d: %s", got, calls)
	}
}

// #173 的清单会保留不可用设备。默认设备已知不可用时不探测 options，
// 否则 scanimage -A 打开失败会让整个首屏 500，设备列表和记录都拿不到。
func TestScanBootstrapSkipsOptionsForUnavailableDefaultDevice(t *testing.T) {
	fake := newFakeScanTools(t)
	fake.setOptions(t, scanBootstrapOptionsFixture)
	useLocalScanEnv(t)

	clock := newAvailabilityTestClock()
	cache := newAvailabilityCache(t, clock)
	fake.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
	fake.failCheckDevices(t, "fake:flatbed")

	seedAvailabilityDevices(t, cache)
	triggerDeviceCheckRound(t, cache)
	devices := cache.snapshot()
	if len(devices) != 1 || devices[0].Status != scanDeviceStatusUnavailable {
		t.Fatalf("可用性检查结果不符合预期: %+v", devices)
	}

	db, user := scheduledTestStore(t)
	prevStore := appStore
	appStore = db
	t.Cleanup(func() { appStore = prevStore })
	sess := auth.Session{UserID: user.ID, Username: user.Username, Role: user.Role}

	body := decodeScanBootstrapResponse(t, doScanBootstrap(t, "/api/scan/bootstrap", sess))
	if len(body.Devices) != 1 || body.Devices[0].Name != "fake:flatbed" ||
		body.Devices[0].Status != scanDeviceStatusUnavailable {
		t.Fatalf("不可用设备仍应随 devices 返回，实得 %+v", body.Devices)
	}
	if body.Options != nil {
		t.Fatalf("默认设备不可用时 options 应为 null，实得 %+v", *body.Options)
	}
	if got := countScanimageInvocations(t, fake, "-A"); got != 1 {
		t.Fatalf("只应被可用性检查探测一次，-A 次数应为 1，实得 %d: %s", got, fake.calls(t))
	}
}
