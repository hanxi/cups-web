package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// issue #165 第四部分（任务书 7.2）的设备发现与可用性测试。
//
// 假 scanimage 见 scan_multipage_test.go 的 newFakeScanTools：
//   - LIST_DELAY / LIST_FAIL / DEVICES_FILE 控制设备查找；
//   - CHECK_DELAY / CHECK_SLOW_DEVICE / CHECK_SLOW_TIMES 控制检查耗时；
//   - CHECK_FAIL_FILE 让指定设备打开失败；
//   - CHECK_TRACE 记录每次检查的开始/结束纳秒时间，用于验证并发上限。
// 时间用可替换的 now 字段模拟，不真的等待 60 秒。

type availabilityTestClock struct {
	mu sync.Mutex
	t  time.Time
}

func newAvailabilityTestClock() *availabilityTestClock {
	return &availabilityTestClock{t: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}
}

func (c *availabilityTestClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *availabilityTestClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// newAvailabilityCache 安装一个用假时钟的清单缓存，测试结束恢复默认缓存。
func newAvailabilityCache(t *testing.T, clock *availabilityTestClock) *scanDeviceCache {
	t.Helper()
	c := &scanDeviceCache{
		ttl:              60 * time.Second,
		now:              clock.now,
		checkTimeout:     2 * time.Second,
		checkConcurrency: defaultScanDeviceCheckConcurrency,
	}
	prev := defaultScanDeviceCache
	defaultScanDeviceCache = c
	t.Cleanup(func() { defaultScanDeviceCache = prev })
	return c
}

// seedAvailabilityDevices 触发第一次查找并等它结束；此时清单有设备，状态为 unknown。
func seedAvailabilityDevices(t *testing.T, c *scanDeviceCache) {
	t.Helper()
	if _, _, err := c.get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	waitAvailabilityIdle(t, c)
}

// waitAvailabilityIdle 等后台查找/检查轮次结束（最多 10 秒）。
func waitAvailabilityIdle(t *testing.T, c *scanDeviceCache) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c.mu.Lock()
		busy := c.discovering || c.checking
		c.mu.Unlock()
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("设备查找/检查后台任务超时未结束")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// markAllDevicesChecked 把所有设备的检查时间设为当前假时间，可用来单独触发查找。
func markAllDevicesChecked(c *scanDeviceCache) {
	c.mu.Lock()
	now := c.nowTime()
	for _, e := range c.devices {
		e.checkedAt = now
	}
	c.mu.Unlock()
}

// triggerDeviceCheckRound 触发并等待一轮检查。
func triggerDeviceCheckRound(t *testing.T, c *scanDeviceCache) {
	t.Helper()
	if _, _, err := c.get(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	waitAvailabilityIdle(t, c)
}

func scanDevicesOutput(names ...string) string {
	var b strings.Builder
	for i, name := range names {
		fmt.Fprintf(&b, "device `%s' is a Fake scanner %d\n", name, i+1)
	}
	return b.String()
}

func findAvailabilityDevice(t *testing.T, c *scanDeviceCache, name string) (ScanDevice, bool) {
	t.Helper()
	for _, d := range c.snapshot() {
		if d.Name == name {
			return d, true
		}
	}
	return ScanDevice{}, false
}

func deviceNames(t *testing.T, c *scanDeviceCache) []string {
	t.Helper()
	snapshot := c.snapshot()
	names := make([]string, 0, len(snapshot))
	for _, d := range snapshot {
		names = append(names, d.Name)
	}
	return names
}

func countCheckCalls(t *testing.T, f *fakeScanTools, device string) int {
	t.Helper()
	return strings.Count(f.calls(t), "scanimage -A -d "+device)
}

// maxConcurrentDeviceChecks 从 CHECK_TRACE 里算同一时刻最多有多少个检查。
func maxConcurrentDeviceChecks(t *testing.T, trace string) int {
	t.Helper()
	type event struct {
		ts    int64
		delta int
	}
	var events []event
	for _, line := range strings.Split(strings.TrimSpace(trace), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		ts, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil {
			t.Fatalf("检查轨迹时间戳解析失败 %q: %v", line, err)
		}
		delta := 0
		switch fields[0] {
		case "start":
			delta = 1
		case "end":
			delta = -1
		default:
			continue
		}
		events = append(events, event{ts: ts, delta: delta})
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].ts != events[j].ts {
			return events[i].ts < events[j].ts
		}
		// 同一时刻先算结束，避免把毫秒级的交接算成并发。
		return events[i].delta < events[j].delta
	})
	cur, max := 0, 0
	for _, e := range events {
		cur += e.delta
		if cur > max {
			max = cur
		}
	}
	return max
}

// 7.2 首屏回归：清单为空且首次查找进行中时，请求等这次查找结束并返回设备。
func TestScanDevicesEmptyListWaitsForFirstDiscovery(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	t.Setenv("LIST_DELAY", "0.3")

	devices, _, err := c.get(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("清单为空时应等首次查找完成并返回设备，实得 %+v", devices)
	}
	c.mu.Lock()
	discovering := c.discovering
	c.mu.Unlock()
	if discovering {
		t.Fatal("请求返回时首次查找应已结束")
	}
	if got := countScanimageInvocations(t, f, "-L"); got != 1 {
		t.Fatalf("首次查找应只执行一次，-L 实得 %d", got)
	}
}

// 7.2 首屏回归：清单为空是因为上次查找失败时，后续请求立刻返回空列表，不再等。
func TestScanDevicesEmptyListAfterFailedDiscoveryReturnsImmediately(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	f.failScanimageList(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)

	first, _, err := c.get(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 0 {
		t.Fatalf("查找失败后清单应为空，实得 %+v", first)
	}
	if got := countScanimageInvocations(t, f, "-L"); got != 1 {
		t.Fatalf("首次失败查找应执行一次，-L 实得 %d", got)
	}

	start := time.Now()
	second, _, err := c.get(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Fatalf("查找失败后清单应仍为空，实得 %+v", second)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("查找已失败且没有进行中的查找时应立刻返回，实得耗时 %v", elapsed)
	}
	if got := countScanimageInvocations(t, f, "-L"); got != 1 {
		t.Fatalf("60 秒内不应重复触发失败查找，-L 仍应为 1，实得 %d", got)
	}
}

// 7.2 验收 1：清单非空时请求立刻返回，后台查找未结束时也返回旧清单。
func TestScanDevicesListReturnsImmediatelyWhileDiscoveryInFlight(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)
	if got := countScanimageInvocations(t, f, "-L"); got != 1 {
		t.Fatalf("首次查找应调用一次 scanimage -L，实得 %d", got)
	}

	// 让查找超时（60 秒），但设备检查仍新鲜，隔离出「查找」这一条路径。
	clock.advance(61 * time.Second)
	markAllDevicesChecked(c)
	t.Setenv("LIST_DELAY", "1")

	req := httptest.NewRequest(http.MethodGet, "/api/scan/devices", nil)
	rec := httptest.NewRecorder()
	scanListDevicesHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("设备列表应返回 200，得 %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Devices []ScanDevice `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Devices) != 2 {
		t.Fatalf("清单非空时应返回现有设备，得 %+v", body.Devices)
	}

	c.mu.Lock()
	discovering := c.discovering
	c.mu.Unlock()
	if !discovering {
		t.Fatal("请求应已触发后台查找且尚未结束（说明请求没有等待查找）")
	}

	waitAvailabilityIdle(t, c)
	if got := countScanimageInvocations(t, f, "-L"); got != 2 {
		t.Fatalf("后台查找应执行一次，-L 共 2 次，实得 %d", got)
	}
}

// 7.2 验收 2：距上次查找超过 60 秒的并发请求只触发一次查找。
func TestScanDevicesConcurrentRequestsSingleDiscovery(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)
	if got := countScanimageInvocations(t, f, "-L"); got != 1 {
		t.Fatalf("首次查找应为 1 次，实得 %d", got)
	}

	clock.advance(61 * time.Second)
	markAllDevicesChecked(c)
	t.Setenv("LIST_DELAY", "0.3")

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, _ = c.get(t.Context(), false)
		}()
	}
	close(start)
	wg.Wait()
	waitAvailabilityIdle(t, c)

	if got := countScanimageInvocations(t, f, "-L"); got != 2 {
		t.Fatalf("并发请求只应触发一次新查找，-L 共 2 次，实得 %d: %s", got, f.calls(t))
	}
}

// 7.2 验收 3：一轮检查同时运行的设备数不超过 4；同一时刻只起一轮。
func TestScanAvailabilityCheckConcurrencyAtMostFour(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	f.setScanimageDevices(t, scanDevicesOutput("fake:dev1", "fake:dev2", "fake:dev3", "fake:dev4", "fake:dev5"))
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	c.checkTimeout = 5 * time.Second
	seedAvailabilityDevices(t, c)
	if got := len(c.snapshot()); got != 5 {
		t.Fatalf("应有 5 台设备，实得 %d", got)
	}

	tracePath := f.traceChecks(t)
	t.Setenv("CHECK_DELAY", "0.5")

	// 检查进行中再来几轮请求，也不应该再启动一轮检查。
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = c.get(t.Context(), false)
		}()
	}
	wg.Wait()
	waitAvailabilityIdle(t, c)

	trace, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	max := maxConcurrentDeviceChecks(t, string(trace))
	if max > 4 {
		t.Fatalf("同时运行的检查不应超过 4 台，实得 %d", max)
	}
	if max != 4 {
		t.Fatalf("5 台设备应跑满 4 路并发，实得 %d", max)
	}
	total := 0
	for i := 1; i <= 5; i++ {
		total += countCheckCalls(t, f, fmt.Sprintf("fake:dev%d", i))
	}
	if total != 5 {
		t.Fatalf("一轮检查应每台一次共 5 次，实得 %d: %s", total, f.calls(t))
	}
}

// 7.2 验收 4（前半）：第一次超时、马上重试成功时状态是 available。
func TestScanAvailabilityTimeoutThenSuccessIsAvailable(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	f.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	c.checkTimeout = 100 * time.Millisecond
	seedAvailabilityDevices(t, c)

	t.Setenv("CHECK_DELAY", "0.5")
	t.Setenv("CHECK_SLOW_DEVICE", "fake:flatbed")
	t.Setenv("CHECK_SLOW_TIMES", "1")
	triggerDeviceCheckRound(t, c)

	device, ok := findAvailabilityDevice(t, c, "fake:flatbed")
	if !ok {
		t.Fatal("设备应仍在清单里")
	}
	if device.Status != scanDeviceStatusAvailable {
		t.Fatalf("第一次超时第二次成功应为 available，实得 %q", device.Status)
	}
	if device.CheckedAt == "" {
		t.Fatal("检查完成后应写入 checkedAt")
	}
	if got := countCheckCalls(t, f, "fake:flatbed"); got != 2 {
		t.Fatalf("超时后应马上再检查一次，-A 共 2 次，实得 %d: %s", got, f.calls(t))
	}
}

// 7.2 验收 4（后半）：两次都超时是 unavailable；打开失败直接 unavailable（只检查一次）。
func TestScanAvailabilityTwoTimeoutsAndOpenFailure(t *testing.T) {
	t.Run("two timeouts", func(t *testing.T) {
		f := newFakeScanTools(t)
		useLocalScanEnv(t)
		f.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
		clock := newAvailabilityTestClock()
		c := newAvailabilityCache(t, clock)
		c.checkTimeout = 100 * time.Millisecond
		seedAvailabilityDevices(t, c)

		t.Setenv("CHECK_DELAY", "0.5")
		triggerDeviceCheckRound(t, c)

		device, ok := findAvailabilityDevice(t, c, "fake:flatbed")
		if !ok {
			t.Fatal("设备应仍在清单里")
		}
		if device.Status != scanDeviceStatusUnavailable {
			t.Fatalf("两次都超时应为 unavailable，实得 %q", device.Status)
		}
		if device.CheckedAt == "" {
			t.Fatal("检查完成后应写入 checkedAt")
		}
		if got := countCheckCalls(t, f, "fake:flatbed"); got != 2 {
			t.Fatalf("两次都超时也应只重试一次，-A 共 2 次，实得 %d", got)
		}
	})

	t.Run("open failure", func(t *testing.T) {
		f := newFakeScanTools(t)
		useLocalScanEnv(t)
		f.setScanimageDevices(t, scanDevicesOutput("fake:flatbed"))
		clock := newAvailabilityTestClock()
		c := newAvailabilityCache(t, clock)
		seedAvailabilityDevices(t, c)

		f.failCheckDevices(t, "fake:flatbed")
		triggerDeviceCheckRound(t, c)

		device, ok := findAvailabilityDevice(t, c, "fake:flatbed")
		if !ok {
			t.Fatal("设备应仍在清单里")
		}
		if device.Status != scanDeviceStatusUnavailable {
			t.Fatalf("打开失败应为 unavailable，实得 %q", device.Status)
		}
		if got := countCheckCalls(t, f, "fake:flatbed"); got != 1 {
			t.Fatalf("打开失败不应重试，-A 共 1 次，实得 %d", got)
		}
	})
}

// 7.2 验收 5：有扫描任务的设备被跳过，状态与检查时间保持不变。
func TestScanAvailabilitySkipsBusyDevice(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)
	triggerDeviceCheckRound(t, c)

	const busy, free = "fake:flatbed", "fake:feeder"
	beforeBusy, ok := findAvailabilityDevice(t, c, busy)
	if !ok || beforeBusy.Status != scanDeviceStatusAvailable {
		t.Fatalf("前置检查应让设备 available: %+v", beforeBusy)
	}
	beforeFree, _ := findAvailabilityDevice(t, c, free)
	busyCalls := countCheckCalls(t, f, busy)
	freeCalls := countCheckCalls(t, f, free)

	// 模拟设备正在扫描（与 scanCreateJobHandler 同一套设备占用记录）。
	jobID, acquired := tryAcquireScanDevice(busy)
	if !acquired {
		t.Fatal("设备应能被占用")
	}
	t.Cleanup(func() { releaseScanDeviceByID(busy, jobID) })

	clock.advance(61 * time.Second)
	triggerDeviceCheckRound(t, c)

	afterBusy, ok := findAvailabilityDevice(t, c, busy)
	if !ok {
		t.Fatal("正在扫描的设备不应被移出清单")
	}
	if afterBusy.Status != beforeBusy.Status || afterBusy.CheckedAt != beforeBusy.CheckedAt {
		t.Fatalf("正在扫描的设备应保留原状态和检查时间: before=%+v after=%+v", beforeBusy, afterBusy)
	}
	if got := countCheckCalls(t, f, busy); got != busyCalls {
		t.Fatalf("正在扫描的设备不应被检查，-A: %d -> %d", busyCalls, got)
	}
	afterFree, _ := findAvailabilityDevice(t, c, free)
	if afterFree.CheckedAt == beforeFree.CheckedAt {
		t.Fatalf("空闲设备应重新检查并更新 checkedAt: %+v", afterFree)
	}
	if got := countCheckCalls(t, f, free); got != freeCalls+1 {
		t.Fatalf("空闲设备应被检查一次，-A: %d -> %d", freeCalls, got)
	}
}

// 7.2 验收 6：设备只在「最近一次查找未找到且不可用」时移出清单。
func TestScanDevicesRemovalRequiresNotFoundAndUnavailable(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	f.setScanimageDevices(t, scanDevicesOutput("fake:A", "fake:B", "fake:C"))
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)

	// 第一轮检查：A 成功，B/C 失败。
	f.failCheckDevices(t, "fake:B", "fake:C")
	triggerDeviceCheckRound(t, c)

	// 第二次查找只找到 C，另有新设备 D。
	f.setScanimageDevices(t, scanDevicesOutput("fake:C", "fake:D"))
	if _, err := c.lookupDevices(t.Context()); err != nil {
		t.Fatal(err)
	}

	names := strings.Join(deviceNames(t, c), ",")
	if names != "fake:A,fake:C,fake:D" {
		t.Fatalf("移出/并入结果不对: 实得 %s", names)
	}
	a, _ := findAvailabilityDevice(t, c, "fake:A")
	if a.Status != scanDeviceStatusAvailable {
		t.Fatalf("未找到但仍可用的设备应保留原状态: %+v", a)
	}
	cc, _ := findAvailabilityDevice(t, c, "fake:C")
	if cc.Status != scanDeviceStatusUnavailable {
		t.Fatalf("仍能找到的设备应保留原状态: %+v", cc)
	}
	d, _ := findAvailabilityDevice(t, c, "fake:D")
	if d.Status != scanDeviceStatusUnknown {
		t.Fatalf("新发现的设备应为 unknown: %+v", d)
	}

	// 再检查一轮，A 失败：上次查找没找到它，且这次不可用，于是移出清单。
	clock.advance(61 * time.Second)
	f.failCheckDevices(t, "fake:A")
	triggerDeviceCheckRound(t, c)

	names = strings.Join(deviceNames(t, c), ",")
	if names != "fake:C,fake:D" {
		t.Fatalf("检查后未找到且不可用的设备应被移出: 实得 %s", names)
	}
}

// 7.2 验收 7：force=1 立刻返回，状态全变 unknown、清单不清空，随后重新查找和检查。
func TestScanDevicesForceResetsStatusAndRechecks(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)
	triggerDeviceCheckRound(t, c)
	beforeList := countScanimageInvocations(t, f, "-L")
	beforeCheck := strings.Count(f.calls(t), "scanimage -A -d ")

	f.setScanimageDevices(t, scanDevicesOutput("fake:flatbed", "fake:feeder", "fake:extra"))
	t.Setenv("LIST_DELAY", "0.5")

	req := httptest.NewRequest(http.MethodGet, "/api/scan/devices?force=1", nil)
	rec := httptest.NewRecorder()
	scanListDevicesHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("force 刷新应返回 200，得 %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Devices []ScanDevice `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Devices) != 2 {
		t.Fatalf("force 不应清空旧清单，应立刻返回 2 台，得 %+v", body.Devices)
	}
	for _, d := range body.Devices {
		if d.Status != scanDeviceStatusUnknown {
			t.Fatalf("force 后所有设备应为 unknown，得 %+v", d)
		}
		if d.CheckedAt != "" {
			t.Fatalf("force 后应清空检查时间，得 %+v", d)
		}
	}
	c.mu.Lock()
	discovering := c.discovering
	c.mu.Unlock()
	if !discovering {
		t.Fatal("force 请求应立刻发起查找并立即返回")
	}

	waitAvailabilityIdle(t, c)

	names := strings.Join(deviceNames(t, c), ",")
	if names != "fake:flatbed,fake:feeder,fake:extra" {
		t.Fatalf("查找后应并入新设备: 实得 %s", names)
	}
	for _, name := range []string{"fake:flatbed", "fake:feeder", "fake:extra"} {
		d, _ := findAvailabilityDevice(t, c, name)
		if d.Status != scanDeviceStatusAvailable {
			t.Fatalf("查找后应发起检查并更新状态，%s = %+v", name, d)
		}
	}
	if got := countScanimageInvocations(t, f, "-L"); got != beforeList+1 {
		t.Fatalf("force 应重新查找一次，-L: %d -> %d", beforeList, got)
	}
	if got := strings.Count(f.calls(t), "scanimage -A -d "); got != beforeCheck+3 {
		t.Fatalf("force 后应检查 3 台设备，-A: %d -> %d", beforeCheck, got)
	}
}

// 7.2 核心模型：查找失败时清单不变（即使检查结果不可用也不移出）。
func TestScanDevicesDiscoveryFailureKeepsList(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	seedAvailabilityDevices(t, c)
	triggerDeviceCheckRound(t, c)
	before := strings.Join(deviceNames(t, c), ",")

	clock.advance(61 * time.Second)
	f.failScanimageList(t)
	f.failCheckDevices(t, "fake:flatbed", "fake:feeder")
	triggerDeviceCheckRound(t, c)

	if got := strings.Join(deviceNames(t, c), ","); got != before {
		t.Fatalf("查找失败时清单应不变: %s -> %s", before, got)
	}
	if got := countScanimageInvocations(t, f, "-L"); got != 2 {
		t.Fatalf("查找失败也应计入上次查找时间，-L 共 2 次，实得 %d", got)
	}
	for _, d := range c.snapshot() {
		if d.Status != scanDeviceStatusUnavailable {
			t.Fatalf("检查失败应记为 unavailable: %+v", d)
		}
	}
}

// 7.2 核心模型：每台检查完立即更新状态与时间，不等整轮结束。
func TestScanAvailabilityUpdatesEachDeviceImmediately(t *testing.T) {
	f := newFakeScanTools(t)
	useLocalScanEnv(t)
	f.setScanimageDevices(t, scanDevicesOutput("fake:fast", "fake:slow"))
	clock := newAvailabilityTestClock()
	c := newAvailabilityCache(t, clock)
	c.checkTimeout = 5 * time.Second
	seedAvailabilityDevices(t, c)

	t.Setenv("CHECK_DELAY", "0.5")
	t.Setenv("CHECK_SLOW_DEVICE", "fake:slow")
	if _, _, err := c.get(t.Context(), false); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		fast, _ := findAvailabilityDevice(t, c, "fake:fast")
		slow, _ := findAvailabilityDevice(t, c, "fake:slow")
		if fast.Status == scanDeviceStatusAvailable && slow.Status == scanDeviceStatusChecking {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("应看到快设备已 available、慢设备仍 checking: fast=%+v slow=%+v", fast, slow)
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitAvailabilityIdle(t, c)
	if slow, _ := findAvailabilityDevice(t, c, "fake:slow"); slow.Status != scanDeviceStatusAvailable {
		t.Fatalf("慢设备检查完成后应为 available: %+v", slow)
	}
}
