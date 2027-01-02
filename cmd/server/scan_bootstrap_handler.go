package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"cups-web/internal/auth"
	"cups-web/internal/store"
)

// GET /api/scan/bootstrap —— 扫描页首屏聚合接口。
//
// 一次返回首屏需要的 devices / records / options / activeJob，替代前端逐个请求
// /api/scan/devices、/api/scan/records、/api/scan/options 与 /api/scan/jobs/{id}：
//   - devices 复用 /api/scan/devices 的读取，但不带 force，只读服务端缓存清单；
//   - records 复用 /api/scan/records 的权限过滤与数据读取；
//   - options 是默认设备的 /api/scan/options 结果，没有设备或默认设备已知不可用
//     时为 null（#173 会保留不可用设备；这时不探测 options，避免整个首屏 500，
//     前端会照常单独请求 options 并在失败时保留默认选项）；默认设备与前端
//     applyScanDevices 的选中规则一致（优先 available，其次非 unavailable，
//     最后第一台），因此前端首屏可直接复用，不会因 #173 的可用性分组再补一次
//     options 请求；
//   - activeJob 仅在 resume 合法、任务存在、当前用户有权查看且任务仍处于活动
//     状态（running / awaiting_page / finalizing）时返回其视图，否则为 null。
//
// 各子项直接复用原 handler，因此失败时的状态码与错误文案与原接口一致。
// 路由由 main.go 通过 deploymentFeature(..., "scan") 注册，权限边界
// （RequireSession、ValidateCSRF、APIKeyAuth）与其它扫描接口相同。
func scanBootstrapHandler(w http.ResponseWriter, r *http.Request) {
	sess, err := auth.GetSession(r)
	if err != nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// devices：沿用 /api/scan/devices 的数据读取，但强制去掉 force，避免首屏
	// 触发重新发现（【刷新设备】仍然直接调用 /api/scan/devices?force=1）。
	devicesReq := cloneScanBootstrapRequest(r)
	devicesQuery := devicesReq.URL.Query()
	devicesQuery.Del("force")
	devicesReq.URL.RawQuery = devicesQuery.Encode()
	devicesBody, ok := runScanBootstrapSubHandler(w, scanListDevicesHandler, devicesReq)
	if !ok {
		return
	}
	var devicesResp struct {
		Devices []ScanDevice `json:"devices"`
	}
	if err := json.Unmarshal(devicesBody, &devicesResp); err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("解析扫描设备结果失败: %v", err))
		return
	}
	if devicesResp.Devices == nil {
		devicesResp.Devices = []ScanDevice{}
	}

	// records：沿用 /api/scan/records 的数据读取（含非管理员只看自己的过滤）。
	recordsBody, ok := runScanBootstrapSubHandler(w, scanListRecordsHandler, cloneScanBootstrapRequest(r))
	if !ok {
		return
	}
	var recordsResp struct {
		Records []scanRecordResponse `json:"records"`
	}
	if err := json.Unmarshal(recordsBody, &recordsResp); err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("解析扫描记录结果失败: %v", err))
		return
	}
	if recordsResp.Records == nil {
		recordsResp.Records = []scanRecordResponse{}
	}

	// options：默认设备的 /api/scan/options 结果；无设备或默认设备已知不可用时
	// 不探测。不可用设备由 #173 的清单保留，探测它只会打开失败、让整个首屏
	// 返回 500；前端拿到 null 后会按原逻辑单独请求并在失败时保留默认选项。
	var options map[string]ScanOption
	if defaultDevice := defaultScanBootstrapDevice(devicesResp.Devices); defaultDevice != "" &&
		!scanBootstrapDeviceUnavailable(devicesResp.Devices, defaultDevice) {
		optionsReq := cloneScanBootstrapRequest(r)
		optionsQuery := optionsReq.URL.Query()
		optionsQuery.Set("device", defaultDevice)
		optionsReq.URL.RawQuery = optionsQuery.Encode()
		optionsBody, ok := runScanBootstrapSubHandler(w, scanListOptionsHandler, optionsReq)
		if !ok {
			return
		}
		var optionsResp struct {
			Options map[string]ScanOption `json:"options"`
		}
		if err := json.Unmarshal(optionsBody, &optionsResp); err != nil {
			writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("解析扫描参数结果失败: %v", err))
			return
		}
		options = optionsResp.Options
	}

	resume := strings.TrimSpace(r.URL.Query().Get("resume"))
	writeJSON(w, map[string]any{
		"devices":   devicesResp.Devices,
		"records":   recordsResp.Records,
		"options":   options,
		"activeJob": activeScanJobForResume(resume, sess),
	})
}

// defaultScanBootstrapDevice 选出首屏默认设备，规则与前端 applyScanDevices
// 保持一致（#173 按可用性分组后前端优先选可用设备）：
//   - 第一台 status=available 的设备；
//   - 否则第一台 status 不是 unavailable 的设备；
//   - 否则第一台设备；
//   - 没有设备时返回空串。
//
// 只有后端与前端选中同一台设备，首屏随 bootstrap 返回的 options 才能直接
// 应用；否则前端会按自己的选中结果重新拉 /api/scan/options。
func defaultScanBootstrapDevice(devices []ScanDevice) string {
	for _, d := range devices {
		if d.Status == scanDeviceStatusAvailable {
			return d.Name
		}
	}
	for _, d := range devices {
		if d.Status != scanDeviceStatusUnavailable {
			return d.Name
		}
	}
	if len(devices) > 0 {
		return devices[0].Name
	}
	return ""
}

// scanBootstrapDeviceUnavailable 判断设备是否已被 #173 的可用性检查标记为
// unavailable；未知设备（status 为空 / unknown / checking）仍会探测 options。
func scanBootstrapDeviceUnavailable(devices []ScanDevice, name string) bool {
	for _, d := range devices {
		if d.Name == name {
			return d.Status == scanDeviceStatusUnavailable
		}
	}
	return false
}

// cloneScanBootstrapRequest 复制请求并去掉只为聚合接口服务的 resume 参数。
// 其余查询参数原样保留，使子 handler 看到的过滤条件与原接口一致
// （例如 records 的 start / end / limit / username）。
func cloneScanBootstrapRequest(r *http.Request) *http.Request {
	clone := r.Clone(r.Context())
	query := clone.URL.Query()
	query.Del("resume")
	clone.URL.RawQuery = query.Encode()
	return clone
}

// scanBootstrapRecorder 捕获子 handler 的输出，供聚合接口原样透传错误响应。
// 这里不用 net/http/httptest，避免把测试专用依赖带进生产二进制。
type scanBootstrapRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *scanBootstrapRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *scanBootstrapRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *scanBootstrapRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.body.Write(p)
}

// runScanBootstrapSubHandler 调用原 handler 并返回其 JSON 响应体。
// 子项失败时把原状态码与错误体原样写给客户端并返回 ok=false，
// 保证与直接调用原接口的错误语义一致。
func runScanBootstrapSubHandler(w http.ResponseWriter, handler http.HandlerFunc, r *http.Request) ([]byte, bool) {
	rec := &scanBootstrapRecorder{}
	handler(rec, r)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if rec.status != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return nil, false
	}
	return rec.body.Bytes(), true
}

// scanJobIDPattern 与 /api/scan/jobs/{id} 路由的 id 字符集一致。
var scanJobIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// scanJobStatusActive 对应前端 isActiveScan：这些状态都要继续轮询。
func scanJobStatusActive(status string) bool {
	switch status {
	case scanStatusRunning, scanStatusAwaiting, scanStatusFinalizing:
		return true
	}
	return false
}

// activeScanJobForResume 在锁内快照 resume 指定的任务。仅当 id 合法、任务存在、
// 当前用户有权查看（管理员或任务所有者）且仍处于活动状态时返回视图；其余情况
// 一律返回 nil（与 /api/scan/jobs/{id} 的权限边界和前端「已恢复」条件一致）。
func activeScanJobForResume(resume string, sess auth.Session) *scanJobView {
	if resume == "" || !scanJobIDPattern.MatchString(resume) {
		return nil
	}
	scanJobsMu.Lock()
	defer scanJobsMu.Unlock()
	job, ok := scanJobs[resume]
	if !ok {
		return nil
	}
	if sess.Role != store.RoleAdmin && job.userID != sess.UserID {
		return nil
	}
	if !scanJobStatusActive(job.status) {
		return nil
	}
	return job.viewLocked()
}
