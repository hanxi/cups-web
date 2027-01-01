//go:build !cups_agent

package main

import (
	"context"
	"cups-web/internal/ipp"
	"errors"
	"testing"
	"time"
)

func TestPrinterListRefresh(t *testing.T) {
	calls := 0
	c := printerListCache{load: func() ([]ipp.Printer, error) {
		calls++
		switch calls {
		case 1:
			return []ipp.Printer{{Name: "A"}}, nil
		case 2:
			return nil, errors.New("offline")
		default:
			return []ipp.Printer{}, nil
		}
	}}
	ctx := t.Context()
	for _, force := range []bool{false, false, true, false, true, false} {
		printers, err := c.get(ctx, force)
		if calls == 2 && force {
			if err == nil {
				t.Fatal("expected refresh failure")
			}
		} else if err != nil || (calls < 3 && (len(printers) != 1 || printers[0].Name != "A")) || (calls >= 3 && len(printers) != 0) {
			t.Fatalf("call %d: %v %v", calls, printers, err)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	c.expires = time.Now()
	c.get(ctx, false)
	if calls != 4 {
		t.Fatal("expired result reused")
	}
}

func TestPrinterListPending(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	c := printerListCache{load: func() ([]ipp.Printer, error) {
		close(started)
		<-release
		return nil, nil
	}}
	done := make(chan struct{})
	go func() { defer close(done); c.get(t.Context(), false) }()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := c.get(ctx, true)
	close(release)
	<-done
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
