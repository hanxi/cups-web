//go:build !cups_agent

package main

import (
	"log"
	"net/http"
	"strings"

	"cups-web/internal/auth"
	"cups-web/internal/ipp"
)

// printBootstrapResponse 是打印页首屏聚合接口的响应：
//   - printers：与 GET /api/printers 一致（复用 printerListCache，30s TTL）；
//   - defaultPreset：与 GET /api/print-default 的 preset 一致，未设置时为 null；
//   - presets：与 GET /api/print-presets 一致（含 isDefault 个人默认标记）；
//     guest 不可用预置，此时为 null；
//   - printerInfo：仅当 ?uri= 命中 printers 列表时返回，否则为 null，
//     前端再按原有 /api/printer-info 流程单独获取。
type printBootstrapResponse struct {
	Printers      []ipp.Printer             `json:"printers"`
	DefaultPreset *printPresetResponse      `json:"defaultPreset"`
	Presets       []userPrintPresetResponse `json:"presets"`
	PrinterInfo   *ipp.PrinterInfo          `json:"printerInfo"`
}

func printerListed(printers []ipp.Printer, uri string) bool {
	for _, p := range printers {
		if p.URI == uri {
			return true
		}
	}
	return false
}

// printBootstrapHandler 处理 GET /api/print/bootstrap?uri=<printer_uri>。
// 打印机列表直接复用主程序构造的 printerListCache 实例（与 /api/printers 共享
// 30s 缓存与 singleflight），因此这里接收该实例而不是自己再建一份。
//
// 子项失败语义：printers / defaultPreset / presets 读取失败与原接口一致返回 500；
// printerInfo 失败（或 uri 为空 / 不在 printers 列表）返回 null，由前端回退到
// /api/printer-info，避免打印机状态问题拖垮整个首屏。
func printBootstrapHandler(printerList *printerListCache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		w.Header().Set("Cache-Control", "no-store")

		printers, err := printerList.get(ctx, false)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("[print-bootstrap] list printers failed: %v", err)
				writeJSONError(w, http.StatusInternalServerError, "failed to list printers")
			}
			return
		}

		defaultPreset, err := loadPrintDefaultPreset(ctx)
		if err != nil {
			log.Printf("[print-bootstrap] load default preset failed: %v", err)
			writeJSONError(w, http.StatusInternalServerError, "failed to load print default")
			return
		}

		resp := printBootstrapResponse{
			Printers:      printers,
			DefaultPreset: defaultPreset,
		}

		sess, err := auth.GetSession(r)
		if err != nil {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		// guest 是共享账号，预置会互相覆盖：独立接口直接 403。聚合接口仍需返回
		// printers 供打印页使用，因此以 presets=null 表示该用户不可用预置。
		if !strings.EqualFold(sess.Username, guestUsername) {
			presets, err := listPrintPresetsForUser(ctx, sess.UserID)
			if err != nil {
				log.Printf("[print-bootstrap] list presets failed: %v", err)
				writeJSONError(w, http.StatusInternalServerError, "failed to list print presets")
				return
			}
			resp.Presets = presets
		}

		// 只对 printers 列表里存在的 URI 查状态：既避免任意 URI 触发服务端 IPP
		// 请求，也保证前端拿到的状态与当前可选打印机一致。
		if uri := r.URL.Query().Get("uri"); uri != "" && printerListed(printers, uri) {
			info, err := ipp.GetPrinterAttributes(uri)
			if err != nil {
				// 与 /api/printer-info 的 502 不同，聚合接口降级为 null：
				// 前端会按原有方式单独拉一次 /api/printer-info 并展示错误状态。
				log.Printf("[print-bootstrap] get printer info failed uri=%q: %v", uri, err)
			} else {
				resp.PrinterInfo = info
			}
		}

		writeJSON(w, resp)
	}
}
