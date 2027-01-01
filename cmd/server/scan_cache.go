package main

import (
	"context"
	"log"
	"os"
	"sync"
	"time"
)

// 已知设备清单（issue #165 第四部分）。
//
// 背景：每次进扫描页直接跑 `scanimage -L` 约 10–17 秒，`scanimage -A` 检查
// 可用性又要逐台打开设备。这里在进程内存里维护一份没有过期时间的已知设备
// 清单，每台带 status 与 checkedAt；页面可见期间每 5 秒请求一次列表，清单
// 非空时请求立刻返回当前快照，由请求在后台触发查找和检查（服务端不设定时器，
// 没人打开扫描页就不会有后台工作）。只有清单为空且首次查找正在进行时，请求
// 会等这次查找结束再返回，避免首屏误报「未检测到设备」：
//
//   - 距上次「查找新设备」超过 60 秒且没有查找在进行：后台发起一次查找；
//     查找失败清单不变，成功则并入（新设备 unknown，已有设备保留原状态）。
//   - 有设备还没检查过或检查时间超过 60 秒，且没有检查轮次在进行：后台发起
//     一轮检查（最多 4 台并行、每台最多等 8 秒，正在扫描的设备跳过）。
//   - force=1：清空设备选项缓存（由 handler 完成）、所有设备状态置为 unknown
//     但不清空清单，立刻发起查找，查找结束后发起一轮检查。
//   - 设备移出清单：最近一次查找没找到它，并且检查结果是 unavailable。
//
// `SCAN_DEVICES_CACHE_TTL` 仍可覆盖 60 秒这个间隔；<= 0 时退回旧行为——每次
// 请求同步执行 `scanimage -L`，不维护清单和状态（测试与排障用）。
// 分体部署时清单和检查都在 agent 侧；Web 侧直接转发 `/v1/devices`，不再缓存。

const defaultScanDeviceCacheTTL = 60 * time.Second

const (
	scanDeviceStatusUnknown     = "unknown"
	scanDeviceStatusChecking    = "checking"
	scanDeviceStatusAvailable   = "available"
	scanDeviceStatusUnavailable = "unavailable"
)

// scanDeviceEntry 是清单里的一台设备。found 表示最近一次成功的查找是否
// 找到了它，用来判断「未找到且不可用」的移出条件。
type scanDeviceEntry struct {
	ScanDevice
	found     bool
	checkedAt time.Time
}

func (e *scanDeviceEntry) snapshot() ScanDevice {
	d := e.ScanDevice
	d.Status = e.Status
	if e.checkedAt.IsZero() {
		d.CheckedAt = ""
	} else {
		d.CheckedAt = e.checkedAt.UTC().Format(time.RFC3339)
	}
	return d
}

type scanDeviceCache struct {
	mu  sync.Mutex
	ttl time.Duration
	// now 供测试替换时间来源；为空时用 time.Now。
	now func() time.Time

	devices []*scanDeviceEntry

	// lastDiscovery 是上一次查找结束（无论成败）的时间；零值表示还没查过。
	lastDiscovery time.Time

	discovering   bool
	discoveryDone chan struct{}

	// 查找结束时是否接着发起一轮检查（force 的「查找结束后发起一轮检查」）。
	chainCheckAfterDiscovery bool

	checking       bool
	checkRoundDone chan struct{}
	// 同一设备同一时刻只允许一个检查。
	checkingDevices map[string]bool

	// 测试可覆盖；零值用默认值。
	checkTimeout     time.Duration
	checkConcurrency int
}

var defaultScanDeviceCache = newScanDeviceCacheFromEnv()

// scanDeviceCacheGet 返回当前已知设备清单快照，并在需要时于后台触发查找和
// 检查。清单非空时立即返回；清单为空且首次查找进行中时等这次查找结束。
func scanDeviceCacheGet(ctx context.Context, force bool) ([]ScanDevice, string, error) {
	return defaultScanDeviceCache.get(ctx, force)
}

// scanDeviceCacheGetForValidation 给 options / jobs / probe 等做设备名校验用。
// 清单为空时会等一次正在进行的首次查找，避免页面刚打开时把真实设备判成不存在。
func scanDeviceCacheGetForValidation(ctx context.Context) ([]ScanDevice, string, error) {
	return defaultScanDeviceCache.getForValidation(ctx)
}

// scanDeviceCacheDisabled 供预热逻辑判断是否需要跑。
func scanDeviceCacheDisabled() bool {
	return defaultScanDeviceCache.ttl <= 0
}

func newScanDeviceCacheFromEnv() *scanDeviceCache {
	ttl := defaultScanDeviceCacheTTL
	if v := os.Getenv("SCAN_DEVICES_CACHE_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			ttl = d
		} else {
			log.Printf("[scan] 无法解析 SCAN_DEVICES_CACHE_TTL=%q: %v,回退到 %s", v, err, defaultScanDeviceCacheTTL)
		}
	}
	return &scanDeviceCache{ttl: ttl, now: time.Now}
}

func (c *scanDeviceCache) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// get 返回当前清单快照，并按需在后台发起查找与检查。清单为空且查找正在进行
// （典型是服务/agent 刚启动后的第一次请求）时等这段查找结束；查找已失败或清单
// 非空时立刻返回。force 分支始终立刻返回且不清空清单。
func (c *scanDeviceCache) get(ctx context.Context, force bool) ([]ScanDevice, string, error) {
	if c.ttl <= 0 {
		return listScanDevicesWithForce(ctx, force)
	}
	if useCUPSAgent() {
		// 分体部署：清单、查找和检查都在 agent 侧，Web 不再自己缓存。
		return listScanDevicesWithForce(ctx, force)
	}

	c.mu.Lock()
	now := c.nowTime()
	if force {
		// 状态清空但清单保留，页面不会闪空；查找完成后接着检查一轮。
		for _, e := range c.devices {
			e.Status = scanDeviceStatusUnknown
			e.checkedAt = time.Time{}
		}
		c.startDiscoveryLocked(true)
		devices := c.snapshotLocked()
		c.mu.Unlock()
		return devices, "", nil
	}
	if c.lastDiscovery.IsZero() || now.Sub(c.lastDiscovery) > c.ttl {
		c.startDiscoveryLocked(false)
	}
	c.maybeStartCheckRoundLocked()

	// 只有「还没拿到过清单」时才等这一次首次查找；清单非空或查找已失败
	// （没有进行中的查找）时不等，避免每次请求都白等一个超时。
	var wait <-chan struct{}
	if len(c.devices) == 0 && c.discovering && c.discoveryDone != nil {
		wait = c.discoveryDone
	}
	devices := c.snapshotLocked()
	c.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
		}
		devices = c.snapshot()
	}
	return devices, "", nil
}

// getForValidation 返回设备名校验用的清单。清单为空时等一次正在进行的
// 首次查找；不额外阻塞已有清单的请求。
func (c *scanDeviceCache) getForValidation(ctx context.Context) ([]ScanDevice, string, error) {
	if c.ttl <= 0 || useCUPSAgent() {
		return listScanDevicesWithForce(ctx, false)
	}
	devices, raw, err := c.get(ctx, false)
	if err != nil || len(devices) > 0 {
		return devices, raw, err
	}
	c.waitForDiscovery(ctx)
	return c.snapshot(), "", nil
}

// waitForDiscovery 在清单仍为空且查找正在进行时等它结束（受 ctx 限制）。
func (c *scanDeviceCache) waitForDiscovery(ctx context.Context) {
	c.mu.Lock()
	if len(c.devices) > 0 || !c.discovering || c.discoveryDone == nil {
		c.mu.Unlock()
		return
	}
	done := c.discoveryDone
	c.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// startDiscoveryLocked 发起一次后台查找（单飞）。调用方必须持有 c.mu。
func (c *scanDeviceCache) startDiscoveryLocked(chainCheck bool) {
	if c.discovering {
		if chainCheck {
			c.chainCheckAfterDiscovery = true
		}
		return
	}
	c.discovering = true
	c.discoveryDone = make(chan struct{})
	if chainCheck {
		c.chainCheckAfterDiscovery = true
	}
	done := c.discoveryDone
	go func() {
		// 后台查找用独立 context，避免发起请求的页面断开把结果扔掉。
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := c.lookupDevices(ctx)

		c.mu.Lock()
		c.lastDiscovery = c.nowTime()
		c.discovering = false
		c.discoveryDone = nil
		close(done)
		chain := c.chainCheckAfterDiscovery
		c.chainCheckAfterDiscovery = false
		if chain {
			c.maybeStartCheckRoundLocked()
		}
		c.mu.Unlock()
		if err != nil {
			log.Printf("[scan] 设备查找失败（保留现有清单）: %v", err)
		}
	}()
}

// lookupDevices 执行一次 `scanimage -L` 并把结果并入清单；失败时清单不变。
func (c *scanDeviceCache) lookupDevices(ctx context.Context) ([]ScanDevice, error) {
	devices, _, err := listScanDevicesWithForce(ctx, false)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.mergeDiscoveryLocked(devices)
	c.mu.Unlock()
	return devices, nil
}

// mergeDiscoveryLocked 把一次成功查找的结果并入清单：新设备是 unknown，
// 已有设备保留原状态；最近一次没找到且当前不可用的设备移出清单。调用方
// 必须持有 c.mu。
func (c *scanDeviceCache) mergeDiscoveryLocked(devices []ScanDevice) {
	found := make(map[string]ScanDevice, len(devices))
	order := make([]string, 0, len(devices))
	for _, d := range devices {
		if d.Name == "" {
			continue
		}
		if _, ok := found[d.Name]; ok {
			continue
		}
		found[d.Name] = d
		order = append(order, d.Name)
	}

	seen := make(map[string]bool, len(c.devices))
	kept := c.devices[:0]
	for _, e := range c.devices {
		seen[e.Name] = true
		d, ok := found[e.Name]
		if !ok {
			e.found = false
			if e.Status == scanDeviceStatusUnavailable {
				continue
			}
			kept = append(kept, e)
			continue
		}
		e.found = true
		e.Vendor, e.Model, e.Kind = d.Vendor, d.Model, d.Kind
		kept = append(kept, e)
	}
	for _, name := range order {
		if seen[name] {
			continue
		}
		d := found[name]
		e := &scanDeviceEntry{ScanDevice: d, found: true}
		e.Status = scanDeviceStatusUnknown
		e.CheckedAt = ""
		kept = append(kept, e)
	}
	c.devices = kept
}

// maybeStartCheckRoundLocked 在清单里有设备需要检查且没有轮次在进行时，
// 发起一轮后台检查。调用方必须持有 c.mu。
func (c *scanDeviceCache) maybeStartCheckRoundLocked() {
	if c.checking {
		return
	}
	now := c.nowTime()
	need := false
	for _, e := range c.devices {
		if !scanDeviceNeedsCheck(e, now, c.ttl) {
			continue
		}
		// 正在扫描的设备这一轮跳过，也不因为它单独发起新轮次。
		if scanDeviceInUse(e.Name) {
			continue
		}
		need = true
		break
	}
	if !need {
		return
	}
	c.checking = true
	c.checkRoundDone = make(chan struct{})
	done := c.checkRoundDone
	go func() {
		c.runCheckRound()
		c.mu.Lock()
		c.checking = false
		close(done)
		c.checkRoundDone = nil
		c.mu.Unlock()
	}()
}

func (c *scanDeviceCache) snapshot() []ScanDevice {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *scanDeviceCache) snapshotLocked() []ScanDevice {
	out := make([]ScanDevice, 0, len(c.devices))
	for _, e := range c.devices {
		out = append(out, e.snapshot())
	}
	return out
}
