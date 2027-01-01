package main

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// 设备可用性检查（issue #165 第四部分）。
//
// 一轮检查覆盖清单里所有需要检查的设备：同时最多 4 台，每台最多等 8 秒；
// 第一次超时马上再检查一次，两次都超时或打开失败算 unavailable，成功算
// available；正在有扫描任务的设备跳过并保留原状态；每台检查完立即更新它的
// status 和 checkedAt。检查只执行 `scanimage -A -d <设备>`（不启动扫描），
// 分体部署时在 agent 侧执行。

const (
	defaultScanDeviceCheckTimeout     = 8 * time.Second
	defaultScanDeviceCheckConcurrency = 4
)

type scanAvailabilityOutcome int

const (
	scanAvailabilityAvailable scanAvailabilityOutcome = iota
	scanAvailabilityFailed
	scanAvailabilityTimeout
)

func (c *scanDeviceCache) checkTimeoutValue() time.Duration {
	if c.checkTimeout > 0 {
		return c.checkTimeout
	}
	return defaultScanDeviceCheckTimeout
}

func (c *scanDeviceCache) checkConcurrencyValue() int {
	if c.checkConcurrency > 0 {
		return c.checkConcurrency
	}
	return defaultScanDeviceCheckConcurrency
}

// scanDeviceNeedsCheck 判断一台设备是否满足「还没检查过或检查时间超过间隔」。
func scanDeviceNeedsCheck(e *scanDeviceEntry, now time.Time, ttl time.Duration) bool {
	return e.checkedAt.IsZero() || now.Sub(e.checkedAt) > ttl
}

// runCheckRound 按启动时确定的计划检查所有需要检查的设备。round 进行中的
// 单飞由调用方（maybeStartCheckRoundLocked）保证。
func (c *scanDeviceCache) runCheckRound() {
	c.mu.Lock()
	now := c.nowTime()
	plan := make([]string, 0, len(c.devices))
	for _, e := range c.devices {
		if !scanDeviceNeedsCheck(e, now, c.ttl) {
			continue
		}
		if scanDeviceInUse(e.Name) {
			continue // 正在扫描的设备这一轮跳过，保留原状态
		}
		plan = append(plan, e.Name)
	}
	c.mu.Unlock()
	if len(plan) == 0 {
		return
	}

	concurrency := c.checkConcurrencyValue()
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > len(plan) {
		concurrency = len(plan)
	}
	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for device := range jobs {
				c.checkDevice(device)
			}
		}()
	}
	for _, device := range plan {
		jobs <- device
	}
	close(jobs)
	wg.Wait()
}

// checkDevice 检查一台设备并在完成后立刻更新状态与时间；设备等待期间若
// 有扫描任务占用则跳过，保留进入检查前的状态。
func (c *scanDeviceCache) checkDevice(device string) {
	c.mu.Lock()
	if c.checkingDevices == nil {
		c.checkingDevices = map[string]bool{}
	}
	if c.checkingDevices[device] {
		c.mu.Unlock()
		return
	}
	var entry *scanDeviceEntry
	for _, e := range c.devices {
		if e.Name == device {
			entry = e
			break
		}
	}
	if entry == nil || scanDeviceInUse(device) {
		c.mu.Unlock()
		return
	}
	c.checkingDevices[device] = true
	entry.Status = scanDeviceStatusChecking
	c.mu.Unlock()

	// 第一次超时马上再检查一次；打开失败直接算不可用，不重试。
	timeout := c.checkTimeoutValue()
	outcome := probeScanDeviceAvailability(context.Background(), device, timeout)
	if outcome == scanAvailabilityTimeout {
		outcome = probeScanDeviceAvailability(context.Background(), device, timeout)
	}
	status := scanDeviceStatusUnavailable
	if outcome == scanAvailabilityAvailable {
		status = scanDeviceStatusAvailable
	}

	c.mu.Lock()
	delete(c.checkingDevices, device)
	for i, e := range c.devices {
		if e.Name != device {
			continue
		}
		e.checkedAt = c.nowTime()
		e.Status = status
		// 最近一次查找没找到它，并且这次检查不可用：移出清单。
		if status == scanDeviceStatusUnavailable && !e.found {
			c.devices = append(c.devices[:i], c.devices[i+1:]...)
		}
		break
	}
	c.mu.Unlock()
}

// probeScanDeviceAvailability 执行一次可用性探测（不启动扫描）。
func probeScanDeviceAvailability(ctx context.Context, device string, timeout time.Duration) scanAvailabilityOutcome {
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if host, ok := strings.CutPrefix(device, m7650Prefix); ok {
		cmd = exec.CommandContext(probeCtx, m7650Binary, "--host", host, "--info")
	} else {
		cmd = exec.CommandContext(probeCtx, "scanimage", "-A", "-d", device)
	}
	if err := cmd.Run(); err == nil {
		return scanAvailabilityAvailable
	}
	if probeCtx.Err() == context.DeadlineExceeded {
		return scanAvailabilityTimeout
	}
	return scanAvailabilityFailed
}
