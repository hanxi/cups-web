//go:build !cups_agent

package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"cups-web/internal/ipp"
)

type printerListResult struct {
	done     chan struct{}
	printers []ipp.Printer
	err      error
}

// 每个路由实例对应一个固定的 CUPS 连接。刷新时并发请求共享同一次查询。
type printerListCache struct {
	mu       sync.Mutex
	load     func() ([]ipp.Printer, error)
	pending  *printerListResult
	printers []ipp.Printer
	expires  time.Time
}

func (c *printerListCache) get(ctx context.Context, force bool) ([]ipp.Printer, error) {
	c.mu.Lock()
	if pending := c.pending; pending != nil {
		c.mu.Unlock()
		select {
		case <-pending.done:
			return pending.printers, pending.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if !force && time.Now().Before(c.expires) {
		printers := c.printers
		c.mu.Unlock()
		return printers, nil
	}
	result := &printerListResult{done: make(chan struct{})}
	c.pending = result
	c.mu.Unlock()

	result.printers, result.err = c.load()
	c.mu.Lock()
	if c.pending == result && result.err == nil {
		c.printers = result.printers
		c.expires = time.Now().Add(30 * time.Second)
	}
	if c.pending == result {
		c.pending = nil
	}
	close(result.done)
	c.mu.Unlock()
	return result.printers, result.err
}

func (c *printerListCache) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	printers, err := c.get(r.Context(), r.URL.Query().Get("force") == "1")
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		log.Printf("[printers] list failed: %v", err)
		http.Error(w, "failed to list printers", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(printers)
}
