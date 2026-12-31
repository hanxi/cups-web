package main

import (
	"context"
	"sync"
	"time"
)

// 设备选项缓存（issue #165 第二部分）。
//
// 选项数据很小（每台设备十几行），只放进程内缓存：Web、AIO、agent 进程统一使用；
// 重启后清空，第一次使用某台设备时重新执行 scanimage -A。
// 不设过期时间，只由「刷新设备列表」和「扫描参数被拒绝」触发更新。
//
// 并发：多个请求同时取同一台设备的选项时，只发一次 scanimage -A，其余等待并复用
// 结果（与 scan_cache.go 里设备列表缓存的单飞写法一致）。

type scanOptionLoad struct {
	done chan struct{}
	opts map[string]ScanOption
	raw  string
	err  error
}

var scanOptionCache = struct {
	mu       sync.Mutex
	entries  map[string]map[string]ScanOption
	inflight map[string]*scanOptionLoad
}{
	entries:  map[string]map[string]ScanOption{},
	inflight: map[string]*scanOptionLoad{},
}

// getStoredScanOptions 读取一台设备的已存选项。
func getStoredScanOptions(_ context.Context, device string) (map[string]ScanOption, bool) {
	scanOptionCache.mu.Lock()
	opts, ok := scanOptionCache.entries[device]
	scanOptionCache.mu.Unlock()
	if !ok || opts == nil {
		return nil, false
	}
	return opts, true
}

// saveStoredScanOptions 保存一台设备的选项快照。
func saveStoredScanOptions(_ context.Context, device string, opts map[string]ScanOption) {
	scanOptionCache.mu.Lock()
	scanOptionCache.entries[device] = opts
	scanOptionCache.mu.Unlock()
}

// clearStoredScanOptions 清掉一台设备的选项缓存（参数被拒绝后的重试路径使用）。
func clearStoredScanOptions(_ context.Context, device string) {
	scanOptionCache.mu.Lock()
	delete(scanOptionCache.entries, device)
	scanOptionCache.mu.Unlock()
}

// clearAllStoredScanOptions 清掉全部设备选项缓存（刷新设备列表时使用）。
func clearAllStoredScanOptions(_ context.Context) {
	scanOptionCache.mu.Lock()
	scanOptionCache.entries = map[string]map[string]ScanOption{}
	scanOptionCache.mu.Unlock()
}

// scanDeviceOptionsCached 判断该设备当前是否有可用的已存选项。
func scanDeviceOptionsCached(ctx context.Context, device string) bool {
	_, ok := getStoredScanOptions(ctx, device)
	return ok
}

// loadScanOptionsWithSingleFlight 返回设备选项：命中缓存直接返回；未命中时同一
// 设备的并发调用只执行一次 probe，其余等待并复用结果。
func loadScanOptionsWithSingleFlight(ctx context.Context, device string,
	probe func(context.Context) (map[string]ScanOption, string, error)) (map[string]ScanOption, string, error) {
	scanOptionCache.mu.Lock()
	if opts, ok := scanOptionCache.entries[device]; ok && opts != nil {
		scanOptionCache.mu.Unlock()
		return opts, "", nil
	}
	if load := scanOptionCache.inflight[device]; load != nil {
		scanOptionCache.mu.Unlock()
		return waitScanOptionLoad(ctx, load)
	}
	load := &scanOptionLoad{done: make(chan struct{})}
	scanOptionCache.inflight[device] = load
	scanOptionCache.mu.Unlock()

	// 用独立的 context，避免调用方提前取消把结果扔掉——其它等待者的 ctx 可能还长着。
	loadCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	go func() {
		defer cancel()
		opts, raw, err := probe(loadCtx)
		if err == nil && opts != nil {
			saveStoredScanOptions(loadCtx, device, opts)
		}
		scanOptionCache.mu.Lock()
		delete(scanOptionCache.inflight, device)
		scanOptionCache.mu.Unlock()
		load.opts, load.raw, load.err = opts, raw, err
		close(load.done)
	}()

	return waitScanOptionLoad(ctx, load)
}

func waitScanOptionLoad(ctx context.Context, load *scanOptionLoad) (map[string]ScanOption, string, error) {
	select {
	case <-load.done:
		return load.opts, load.raw, load.err
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
}
