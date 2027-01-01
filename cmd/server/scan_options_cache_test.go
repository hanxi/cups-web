package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func countScanimageInvocations(t *testing.T, f *fakeScanTools, prefix string) int {
	t.Helper()
	return strings.Count(f.calls(t), "scanimage "+prefix)
}

func resetScanOptionMemoryCache() {
	scanOptionCache.mu.Lock()
	scanOptionCache.entries = map[string]map[string]ScanOption{}
	scanOptionCache.inflight = map[string]*scanOptionLoad{}
	scanOptionCache.mu.Unlock()
}

// useLocalScanEnv 让本进程走本机 scanimage 路径（非分体 agent）。
func useLocalScanEnv(t *testing.T) {
	t.Helper()
	t.Setenv("CUPS_WEB_DEPLOYMENT", "")
	t.Setenv("CUPS_AGENT", "")
}

// enterAgentProcessEnv 临时切到 agent 进程的环境（不设置 CUPS_WEB_DEPLOYMENT/CUPS_AGENT），
// 返回恢复函数。用于在同一个测试进程里同时模拟分体部署的 Web 与 agent 两侧。
func enterAgentProcessEnv() func() {
	deployment, hadDeployment := os.LookupEnv("CUPS_WEB_DEPLOYMENT")
	agent, hadAgent := os.LookupEnv("CUPS_AGENT")
	os.Unsetenv("CUPS_WEB_DEPLOYMENT")
	os.Unsetenv("CUPS_AGENT")
	return func() {
		if hadDeployment {
			os.Setenv("CUPS_WEB_DEPLOYMENT", deployment)
		} else {
			os.Unsetenv("CUPS_WEB_DEPLOYMENT")
		}
		if hadAgent {
			os.Setenv("CUPS_AGENT", agent)
		} else {
			os.Unsetenv("CUPS_AGENT")
		}
	}
}

type testAgentProcess struct {
	socket         string
	deviceCache    *scanDeviceCache
	optionEntries  map[string]map[string]ScanOption
	optionInflight map[string]*scanOptionLoad
}

// startTestAgentProcess 在进程内起一个模拟 agent 的 Unix Socket 服务。
// 每个请求处理期间会临时切到 agent 环境，并替换设备发现缓存与选项缓存，
// 避免与同一测试进程里的 Web 侧共享全局状态（真实分体部署是两个进程）。
func startTestAgentProcess(t *testing.T) *testAgentProcess {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	state := &testAgentProcess{
		socket:         socket,
		deviceCache:    &scanDeviceCache{ttl: 0},
		optionEntries:  map[string]map[string]ScanOption{},
		optionInflight: map[string]*scanOptionLoad{},
	}
	agent := cupsAgentHandler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		restoreEnv := enterAgentProcessEnv()
		defer restoreEnv()

		prevCache := defaultScanDeviceCache
		defaultScanDeviceCache = state.deviceCache
		scanOptionCache.mu.Lock()
		prevEntries := scanOptionCache.entries
		prevInflight := scanOptionCache.inflight
		scanOptionCache.entries = state.optionEntries
		scanOptionCache.inflight = state.optionInflight
		scanOptionCache.mu.Unlock()

		defer func() {
			scanOptionCache.mu.Lock()
			state.optionEntries = scanOptionCache.entries
			state.optionInflight = scanOptionCache.inflight
			scanOptionCache.entries = prevEntries
			scanOptionCache.inflight = prevInflight
			scanOptionCache.mu.Unlock()
			defaultScanDeviceCache = prevCache
		}()

		agent.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: handler}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	return state
}

// setupWebToAgent 让当前测试进程充当分体部署的 Web 侧，并连接到模拟 agent。
// 注意：web_lite 构建下 useCUPSAgent() 恒为 false，调用方会退回本机清单/选项
// 缓存路径；相关断言按相对计数或事后状态写，两种构建都成立。
func setupWebToAgent(t *testing.T) {
	t.Helper()
	agent := startTestAgentProcess(t)
	oldTransport := scanTransport
	scanTransport = agentTransport(agent.socket, scanJobTimeout)
	t.Cleanup(func() {
		scanTransport.CloseIdleConnections()
		scanTransport = oldTransport
	})
	t.Setenv("CUPS_WEB_DEPLOYMENT", "docker-web")
	t.Setenv("CUPS_AGENT", "1")
}

// 任务书 6.3 第 1 条：第一次取某设备的选项会调用 scanimage -A 并存下来；
// 第二次不再调用。
func TestListScanOptionsCachesFirstResult(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	ctx := t.Context()

	first, _, err := listScanOptions(ctx, "fake:flatbed")
	if err != nil {
		t.Fatal(err)
	}
	if first["mode"].Type != "list" {
		t.Fatalf("首次探测应返回完整选项: %+v", first)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("第一次取选项应调用 scanimage -A 一次, 实得 %d: %s", got, f.calls(t))
	}

	second, _, err := listScanOptions(ctx, "fake:flatbed")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("第二次应返回已存结果: %+v != %+v", second, first)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("第二次取选项不应再调用 scanimage -A, 实得 %d: %s", got, f.calls(t))
	}
}

// 任务书 6.3 第 2 条：force=1 刷新后，下一次取选项会重新调用 scanimage -A。
func TestScanListDevicesForceClearsStoredOptions(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: 0}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("-A 次数应为 1, 实得 %d", got)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/scan/devices?force=1", nil)
	rec := httptest.NewRecorder()
	scanListDevicesHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("刷新设备应返回 200, 得 %d: %s", rec.Code, rec.Body.String())
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("刷新设备本身不应探测选项, -A 次数=%d", got)
	}

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 2 {
		t.Fatalf("force=1 刷新后应重新探测, -A 次数=%d: %s", got, f.calls(t))
	}
}

// 并发取同一设备的选项时只允许一次 scanimage -A，其余等待后复用结果。
func TestListScanOptionsConcurrentSingleFlight(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	t.Setenv("OPT_DELAY", "0.3")
	ctx := t.Context()

	const workers = 5
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := listScanOptions(ctx, "fake:flatbed")
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("并发取同一设备选项应只调用一次 scanimage -A, 实得 %d: %s", got, f.calls(t))
	}
	// 探测结果被缓存，后续请求继续复用。
	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("探测结果应被缓存复用, -A 次数=%d", got)
	}
}

// 非强制设备列表请求（自动刷新）不会清掉 agent 侧的设备选项缓存。
// 第四部分之后 Web 侧不再缓存设备列表，非 force 请求直接转给 agent。
func TestWebDeviceCacheExpiryKeepsAgentOptions(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	setupWebToAgent(t)
	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: time.Minute}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("agent 首次探测应为 1 次, -A 次数=%d: %s", got, f.calls(t))
	}

	devices, _, err := scanDeviceCacheGet(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if !scanDeviceExists(devices, "fake:flatbed") {
		t.Fatalf("设备列表刷新应返回 fake:flatbed: %+v", devices)
	}

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("非强制刷新不应清掉 agent 选项缓存, -A 次数=%d: %s", got, f.calls(t))
	}
}

// 用户强制刷新会清掉 agent 侧的设备选项缓存。
func TestWebForceRefreshClearsAgentOptions(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	setupWebToAgent(t)
	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: time.Minute}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != 1 {
		t.Fatalf("agent 首次探测应为 1 次, -A 次数=%d: %s", got, f.calls(t))
	}

	req := httptest.NewRequest(http.MethodGet, "/api/scan/devices?force=1", nil)
	rec := httptest.NewRecorder()
	scanListDevicesHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("刷新设备应返回 200, 得 %d: %s", rec.Code, rec.Body.String())
	}

	// force=1 会清空选项缓存，并在后台按需查找设备、发起一轮可用性检查
	//（web_lite 构建下 useCUPSAgent 为 false，走的就是本机清单模型）。
	// 先等后台查找和检查全部结束，再清点并做相对计数，避免与后台的
	// scanimage -A 检查抢时序。
	waitAvailabilityIdle(t, defaultScanDeviceCache)
	afterRefresh := countScanimageInvocations(t, f, "-A")
	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	if got := countScanimageInvocations(t, f, "-A"); got != afterRefresh+1 {
		t.Fatalf("用户强制刷新应清掉选项缓存, 之后只新增 1 次探测: %d -> %d: %s", afterRefresh, got, f.calls(t))
	}
}

// 任务书 6.3 第 4 条（前半）：扫描因参数被拒绝而失败时，会清掉该设备选项、
// 重新探测并重试一次。
func TestRunScanimageRetriesAfterOptionRejected(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	beforeA := countScanimageInvocations(t, f, "-A")
	f.failScanAt(t, 1, "scanimage: setting of option --mode failed: Invalid argument")

	out := filepath.Join(f.dir, "retry.png")
	if err := runScanimage(ctx, &scanBuffer{}, "fake:flatbed", "Color", 200, "Flatbed", "png", out, scanTuning{}); err != nil {
		t.Fatalf("参数被拒绝后应重试并成功: %v", err)
	}
	if got := strings.Count(f.calls(t), "scanimage -d fake:flatbed"); got != 2 {
		t.Fatalf("应实际扫描两次, 实得 %d: %s", got, f.calls(t))
	}
	if got := countScanimageInvocations(t, f, "-A"); got != beforeA+1 {
		t.Fatalf("重试前应重新探测一次, -A: %d -> %d", beforeA, got)
	}
}

// 任务书 6.3 第 4 条（后半）：因其他原因失败时不重试。
func TestRunScanimageDoesNotRetryOnOtherFailure(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	beforeA := countScanimageInvocations(t, f, "-A")
	f.failScanAt(t, 1, "scanimage: Error during device I/O")

	out := filepath.Join(f.dir, "io-error.png")
	if err := runScanimage(ctx, &scanBuffer{}, "fake:flatbed", "Color", 200, "Flatbed", "png", out, scanTuning{}); err == nil {
		t.Fatal("其他原因失败应返回错误")
	}
	if got := strings.Count(f.calls(t), "scanimage -d fake:flatbed"); got != 1 {
		t.Fatalf("其他原因失败不应重试, 实际扫描 %d 次: %s", got, f.calls(t))
	}
	if got := countScanimageInvocations(t, f, "-A"); got != beforeA {
		t.Fatalf("其他原因失败不应重新探测, -A: %d -> %d", beforeA, got)
	}
}

// 任务书 6.3 第 5 条：重试只发生一次，第二次仍失败时任务失败并给出第二次的错误。
func TestRunScanimageRetriesOnlyOnce(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)
	ctx := t.Context()

	if _, _, err := listScanOptions(ctx, "fake:flatbed"); err != nil {
		t.Fatal(err)
	}
	beforeA := countScanimageInvocations(t, f, "-A")
	// 第一次失败退出码 2，第二次失败退出码 3，用于确认返回的是第二次的错误。
	f.failScanAlways(t, "scanimage: Unsupported option value", 2, 1)

	logBuf := &scanBuffer{}
	out := filepath.Join(f.dir, "retry-fail.png")
	err := runScanimage(ctx, logBuf, "fake:flatbed", "Color", 200, "Flatbed", "png", out, scanTuning{})
	if err == nil {
		t.Fatal("第二次仍失败应返回错误")
	}
	if !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("应返回第二次尝试的错误(exit status 3), 实得 %v", err)
	}
	if got := strings.Count(f.calls(t), "scanimage -d fake:flatbed"); got != 2 {
		t.Fatalf("重试只允许一次, 实际扫描 %d 次: %s", got, f.calls(t))
	}
	if got := countScanimageInvocations(t, f, "-A"); got != beforeA+1 {
		t.Fatalf("只应重新探测一次, -A: %d -> %d", beforeA, got)
	}
	if !strings.Contains(logBuf.String(), "fail-2:") {
		t.Fatalf("日志应包含第二次失败的原始输出: %s", logBuf.String())
	}
}

// 经 agent 扫描的路径：agentPageHandler 内部执行 scanimage 时，参数被拒绝
// 也应清掉缓存、重新探测并重试一次，而不是由 Web 侧再重试。
func TestAgentPageRetriesAfterOptionRejected(t *testing.T) {
	f := newFakeScanTools(t)
	f.setOptions(t, scanOptionsM1005Sample)
	useLocalScanEnv(t)

	prevCache := defaultScanDeviceCache
	defaultScanDeviceCache = &scanDeviceCache{ttl: 0}
	t.Cleanup(func() { defaultScanDeviceCache = prevCache })

	path := filepath.Join(f.dir, "agent.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: cupsAgentHandler()}
	go server.Serve(ln)
	defer server.Close()

	oldTransport := scanTransport
	scanTransport = agentTransport(path, scanJobTimeout)
	defer func() {
		scanTransport.CloseIdleConnections()
		scanTransport = oldTransport
	}()

	beforeA := countScanimageInvocations(t, f, "-A")
	f.failScanAt(t, 1, "scanimage: setting of option --mode failed: Invalid argument")
	output := filepath.Join(f.dir, "agent-retry.png")
	page := agentPage{Device: "fake:flatbed", Mode: "Color", DPI: 200, Format: "png"}
	if err := fetchScanPage(t.Context(), &scanBuffer{}, page, output); err != nil {
		t.Fatalf("agent 侧应重试并成功: %v", err)
	}
	if got := strings.Count(f.calls(t), "scanimage -d fake:flatbed"); got != 2 {
		t.Fatalf("agent 侧应实际扫描两次, 实得 %d: %s", got, f.calls(t))
	}
	// agentPageHandler 校验时探测一次，重试前再探测一次。
	if got := countScanimageInvocations(t, f, "-A"); got != beforeA+2 {
		t.Fatalf("agent 侧探测次数应为 %d, 实得 %d", beforeA+2, got)
	}
}
