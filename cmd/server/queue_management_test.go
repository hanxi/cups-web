package main

import (
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueBindingIdentityAndOwnership(t *testing.T) {
	const base = "usb://TSC/TTP?serial=0001"
	const target = base + "&port=1-4.2"
	for _, tc := range []struct {
		name, old, other string
		online           []string
		want             bool
	}{
		{"move", base + "&port=1-1.2", "", []string{target}, true},
		{"legacy", base, "", []string{target}, true},
		{"disconnected", base, "", nil, false},
		{"wrong serial", base + "2", "", []string{target}, false},
		{"occupied", base, target, []string{target}, false},
		{"legacy sibling", base, base, []string{target}, false},
		{"different device at port", base, base + "2&port=1-4.2", []string{target}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if validBinding("label", target, map[string]string{"label": tc.old, "other": tc.other}, tc.online) != tc.want {
				t.Fatal("unexpected binding decision")
			}
		})
	}
	if validBinding("label", base, map[string]string{"label": target}, []string{base}) {
		t.Fatal("removed binding without a port")
	}
}

func TestQueueDeviceDisclosure(t *testing.T) {
	for _, uri := range []string{"smb://example/share", "ipp://user:pass@host/queue", "socket://host?token=value", "file:///output", "usb://user@host/device"} {
		if visibleDevice(uri) != "" {
			t.Error("sensitive or unsupported URI disclosed")
		}
	}
	for _, uri := range []string{"ipp://host/ipp/print", "socket://host:9100", "usb://Canon%20Inc./LBP?serial=1&port=1-1.2"} {
		if visibleDevice(uri) != uri {
			t.Errorf("lost %q", uri)
		}
	}
}

func queueTools(t *testing.T) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "commands")
	t.Setenv("PATH", dir)
	t.Setenv("QUEUE_LOG", log)
	for _, tool := range []string{"cupsreject", "cupsaccept", "lpstat", "lpadmin", "cupsdisable", "lpinfo"} {
		writeFakeTool(t, filepath.Join(dir, tool), `
tool=${0##*/}
echo "$tool $*" >> "$QUEUE_LOG"
case "$tool $1" in
 "cupsdisable B") exit "${FAIL_PAUSE:-0}";;
 "lpstat -v") echo 'device for label: usb://TSC/244?serial=1&port=1-1.1'; echo "$EXTRA_QUEUE";;
 "lpstat -W") echo "$JOBS";;
 "lpinfo -l") echo 'Device: uri = usb://TSC/244?serial=1&port=1-4.1'; echo "$EXTRA_DEVICE";;
 "lpadmin -p") if [ -n "$FAIL_TARGET" ] && [ "$2" = B ] && [ "$4" = "$FAIL_TARGET" ]; then exit 1; fi; exit "${FAIL_ADMIN:-0}";;
esac
`)
	}
	return func() string { b, _ := os.ReadFile(log); return string(b) }
}

func TestQueueDeleteClosesSubmissionWindow(t *testing.T) {
	log := queueTools(t)
	t.Setenv("JOBS", "label-42 alice")
	if err := deleteCheckedQueue(t.Context(), "label", true); !errors.Is(err, errQueueJobs) {
		t.Fatal(err)
	}
	if got := log(); got != "cupsreject label\nlpstat -W not-completed -o label\ncupsaccept label\n" {
		t.Fatal(got)
	}
	t.Setenv("JOBS", "")
	if err := deleteCheckedQueue(t.Context(), "label", false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(log(), "lpstat -W not-completed -o label\nlpadmin -x label\n") {
		t.Fatal(log())
	}
}

func TestQueueAgentRebind(t *testing.T) {
	log := queueTools(t)
	handler := cupsAgentHandler()
	do := func(name, old, port string) int {
		req := httptest.NewRequest("POST", "/api/admin/drivers/manage/"+name+"/bind", strings.NewReader(`{"previous":"usb://TSC/244?serial=1&port=`+old+`","device":"usb://TSC/244?serial=1&port=`+port+`"}`))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	if do("-invalid", "1-1.1", "1-4.1") != 404 || do("label", "1-1.2", "1-4.1") != 409 || do("label", "1-1.1", "1-4.2") != 409 {
		t.Fatal(log())
	}
	if strings.Contains(log(), "cupsdisable") {
		t.Fatal("paused before validation")
	}
	if do("label", "1-1.1", "1-4.1") != 200 || !strings.HasSuffix(log(), "cupsdisable label\nlpadmin -p label -v usb://TSC/244?serial=1&port=1-4.1\n") {
		t.Fatal(log())
	}
	t.Setenv("FAIL_ADMIN", "1")
	if do("label", "1-1.1", "1-4.1") != 502 || strings.Contains(log(), "cupsenable") {
		t.Fatal(log())
	}
}

func TestQueueEditAndRestore(t *testing.T) {
	log := queueTools(t)
	ctx := t.Context()
	existing := map[string]string{"office": "ipp://old/ipp/print"}
	change := queueChange{Info: "Office", Location: "Desk", Shared: new(true), Device: "ipp://new/ipp/print"}
	if err := applyQueueChange(ctx, "office", "edit", change, existing); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(log(), "cupsdisable office\nlpadmin -p office -D Office -L Desk -o printer-is-shared=true -v ipp://new/ipp/print\n") {
		t.Fatal(log())
	}
	if err := applyQueueChange(ctx, "new", "restore", change, existing); !errors.Is(err, errQueueInvalid) {
		t.Fatal("new queue needs an explicit driver")
	}
	change.Model = "everywhere"
	if err := applyQueueChange(ctx, "new", "restore", change, existing); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(log(), "lpadmin -p new -D Office -L Desk -o printer-is-shared=true -m everywhere -v ipp://new/ipp/print\n") {
		t.Fatal(log())
	}
	change.Device = "file:///invalid"
	change.Model = "raw"
	if err := applyQueueChange(ctx, "new", "restore", change, existing); !errors.Is(err, errQueueInvalid) {
		t.Fatal("accepted invalid address")
	}
}

func TestQueueAgentSwap(t *testing.T) {
	log := queueTools(t)
	t.Setenv("EXTRA_QUEUE", "device for peer: usb://TSC/244?serial=1&port=1-4.1")
	t.Setenv("EXTRA_DEVICE", "Device: uri = usb://TSC/244?serial=1&port=1-1.1")
	handler := cupsAgentHandler()
	swap := func(peer string) int {
		req := httptest.NewRequest("POST", "/api/admin/drivers/manage/label/swap", strings.NewReader(`{"previous":"usb://TSC/244?serial=1&port=1-1.1","device":"usb://TSC/244?serial=1&port=1-4.1","peer":"`+peer+`"}`))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	if swap("stale") != 409 || strings.Contains(log(), "cupsdisable") {
		t.Fatal(log())
	}
	if swap("peer") != 200 || !strings.Contains(log(), "cupsdisable label\ncupsdisable peer\n") {
		t.Fatal(log())
	}
}

func TestSwapQueuePorts(t *testing.T) {
	queueTools(t)
	const base = "usb://TSC/244?serial=1"
	const a, b = base + "&port=1-1.1", base + "&port=1-4.1"
	change := queueChange{Peer: "B", Previous: a, Device: b}
	existing := map[string]string{"A": a, "B": b}
	for _, devices := range [][]string{{a}, {b}, {a, b, b}, {a, b, base}} {
		if err := swapQueuePorts(t.Context(), "A", change, existing, devices); !errors.Is(err, errQueueInvalid) {
			t.Fatal(err)
		}
	}
	for _, queues := range []map[string]string{{"A": a, "C": b}, {"A": a, "B": b, "C": a}, {"A": a, "B": b, "C": base}} {
		if err := swapQueuePorts(t.Context(), "A", change, queues, []string{a, b}); !errors.Is(err, errQueueInvalid) {
			t.Fatal(err)
		}
	}
	const commands = "cupsdisable A\ncupsdisable B\nlpadmin -p A -v " + b + "\nlpadmin -p B -v " + a + "\n"
	for _, failure := range []string{"", "pause", "second", "rollback"} {
		t.Run("swap_"+failure, func(t *testing.T) {
			log := queueTools(t)
			want := commands
			if failure == "pause" {
				t.Setenv("FAIL_PAUSE", "1")
				want = "cupsdisable A\ncupsdisable B\n"
			}
			if failure == "second" {
				t.Setenv("FAIL_TARGET", a)
				want += "lpadmin -p B -v " + b + "\nlpadmin -p A -v " + a + "\n"
			}
			if failure == "rollback" {
				t.Setenv("FAIL_ADMIN", "1")
				want = strings.Split(commands, "lpadmin -p B")[0] + "lpadmin -p A -v " + a + "\n"
			}
			err := swapQueuePorts(t.Context(), "A", change, existing, []string{a, b})
			if (err == nil) != (failure == "") || errors.Is(err, errSwapRollback) != (failure == "rollback") || log() != want {
				t.Fatalf("%v: %s", err, log())
			}
		})
	}
}
