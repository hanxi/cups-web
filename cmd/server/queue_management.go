package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"cups-web/internal/ipp"
	"github.com/gorilla/mux"
)

const queueActionPath = "/drivers/manage/{name:[a-zA-Z0-9_][a-zA-Z0-9_.-]*}/{action:pause|resume|accept|reject|default|delete|bind|swap|edit|test|restore}"

var queueMutation sync.Mutex

type managedQueue struct {
	ipp.Printer
	Device  string `json:"device"`
	Port    string `json:"port"`
	Default bool   `json:"default"`
}

func networkDevice(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && slices.Contains([]string{"ipp", "ipps", "socket", "lpd"}, u.Scheme) && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(raw, " \t\r\n@?#")
}

func visibleDevice(raw string) string {
	if networkDevice(raw) || strings.HasPrefix(raw, "usb://") && !strings.Contains(raw, "@") {
		return raw
	}
	return ""
}

func usbDevices(ctx context.Context) ([]string, error) {
	args := []string{"-l", "-v"}
	if lpinfoCapabilities(ctx).Schemes {
		args = append(args, "--include-schemes", "usb")
	}
	out, err := exec.CommandContext(ctx, "lpinfo", args...).Output()
	if err != nil {
		return nil, err
	}
	devices := []string{}
	for _, p := range parseLpinfoDevices(string(out)) {
		if strings.HasPrefix(p.DeviceURI, "usb://") && visibleDevice(p.DeviceURI) != "" {
			devices = append(devices, p.DeviceURI)
		}
	}
	slices.Sort(devices)
	return devices, nil
}

func queueOverview(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	printers, err := ipp.ListPrinters("localhost")
	if err != nil {
		writeJSONError(w, 502, "queue_failed")
		return
	}
	existing, err := readQueueDevices(ctx, true)
	if err != nil && len(printers) > 0 {
		writeJSONError(w, 502, "queue_failed")
		return
	}
	cmd := exec.CommandContext(ctx, "lpstat", "-d")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	_, def, _ := strings.Cut(strings.TrimSpace(string(out)), ": ")
	queues := []managedQueue{}
	for _, p := range printers {
		device := visibleDevice(existing[p.Name])
		_, port := splitUSBPort(device)
		queues = append(queues, managedQueue{p, device, port, p.Name == def})
	}
	var devices []string
	if r.URL.Query().Get("scan") == "1" {
		devices, _ = usbDevices(ctx)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"queues": queues, "devices": devices})
}

type queueChange struct {
	Peer     string `json:"peer"`
	Previous string `json:"previous"`
	Create   bool   `json:"create"`
	Device   string `json:"device"`
	Info     string `json:"info"`
	Location string `json:"location"`
	Shared   *bool  `json:"shared"`
	Model    string `json:"model"`
	TSPL     bool   `json:"tspl"`
}

func validBinding(name, target string, existing map[string]string, devices []string) bool {
	base, port := splitUSBPort(target)
	old, _ := splitUSBPort(existing[name])
	if !strings.HasPrefix(target, "usb://") || !slices.Contains(devices, target) || old != "" && old != base {
		return false
	}
	for other, uri := range existing {
		if other == name {
			continue
		}
		b, p := splitUSBPort(uri)
		if port != "" && p == port || base == b && (port == "" || p == "") {
			return false
		}
	}
	if port == "" {
		if old != "" {
			return false
		}
		matches := 0
		for _, uri := range devices {
			if uri == target {
				matches++
			}
			if b, p := splitUSBPort(uri); b == base && p != "" {
				return false
			}
		}
		return matches == 1
	}
	return true
}

func validQueueModel(ctx context.Context, model, uri string) bool {
	switch model {
	case "raw":
		return true
	case "everywhere":
		return driverlessSchemes[uriScheme(uri)]
	}
	if !validSMBModel(model) {
		return false
	}
	entries, err := cachedPPDEntries(ctx)
	return err == nil && slices.ContainsFunc(entries, func(e PPDEntry) bool { return e.Name == model })
}

func queueAction(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	name, action := vars["name"], vars["action"]
	var change *queueChange
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil || len(name) > 127 || json.Unmarshal(raw, &change) != nil || change == nil {
		writeJSONError(w, 400, "invalid request body")
		return
	}
	if !queueMutation.TryLock() {
		writeJSONError(w, 409, "queue_busy")
		return
	}
	defer queueMutation.Unlock()
	if runningDriverJobID() != "" {
		writeJSONError(w, 409, "queue_busy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	existing, err := readQueueDevices(ctx, true)
	// lpstat -v may fail on a newly installed server without queues.
	if err != nil && action == "restore" {
		if printers, listErr := ipp.ListPrinters("localhost"); listErr == nil && len(printers) == 0 {
			existing = map[string]string{}
			err = nil
		}
	}
	previous, exists := existing[name]
	if err != nil || !exists && action != "restore" || change.Previous != visibleDevice(previous) {
		writeJSONError(w, 409, "queue_changed")
		return
	}
	if action == "restore" && (change.Device == "" || change.Create == exists) {
		writeJSONError(w, 409, "queue_changed")
		return
	}
	if action == "restore" && !exists {
		for other := range existing {
			if strings.EqualFold(name, other) {
				writeJSONError(w, 409, "queue_changed")
				return
			}
		}
	}
	if err := applyQueueChange(ctx, name, action, *change, existing); err != nil {
		switch {
		case errors.Is(err, errQueueInvalid):
			writeJSONError(w, 409, "queue_changed")
		case errors.Is(err, errSwapRollback):
			writeJSONError(w, 502, "queue_swap_rollback")
		case errors.Is(err, errQueueJobs):
			writeJSONError(w, 409, "queue_jobs")
		default:
			writeJSONError(w, 502, "queue_failed")
		}
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

var errQueueInvalid = errors.New("invalid queue change")
var errQueueJobs = errors.New("unfinished print jobs")

func applyQueueChange(ctx context.Context, name, action string, c queueChange, existing map[string]string) error {
	run := func(tool string, args ...string) error { return exec.CommandContext(ctx, tool, args...).Run() }
	previous, exists := existing[name]
	switch action {
	case "swap":
		devices, err := usbDevices(ctx)
		if err != nil {
			return err
		}
		return swapQueuePorts(ctx, name, c, existing, devices)
	case "pause":
		return run("cupsdisable", name)
	case "resume":
		return run("cupsenable", name)
	case "accept":
		return run("cupsaccept", name)
	case "reject":
		return run("cupsreject", name)
	case "default":
		return run("lpadmin", "-d", name)
	case "delete":
		return deleteIdleQueue(ctx, name)
	case "test":
		cmd := exec.CommandContext(ctx, "lp", "-d", name, "-t", "CUPS Web")
		if c.TSPL {
			cmd.Args = append(cmd.Args, "-o", "raw")
			cmd.Stdin = strings.NewReader("CLS\r\nTEXT 12,12,\"3\",0,1,1,\"" + name + "\"\r\nPRINT 1\r\n")
		} else {
			if !exists || isRawQueue(ctx, name) {
				return errQueueInvalid
			}
			cmd.Stdin = strings.NewReader("CUPS Web\n" + name + "\n")
		}
		return cmd.Run()
	case "bind", "edit", "restore":
		args := []string{"-p", name}
		if action != "bind" {
			for _, v := range []string{c.Info, c.Location} {
				if len(v) > 255 || strings.ContainsAny(v, "\x00\r\n") {
					return errQueueInvalid
				}
			}
			args = append(args, "-D", c.Info, "-L", c.Location)
			if c.Shared != nil {
				args = append(args, "-o", "printer-is-shared="+strconv.FormatBool(*c.Shared))
			}
			if c.Model != "" {
				if !validQueueModel(ctx, c.Model, c.Device) {
					return errQueueInvalid
				}
				args = append(args, "-m", c.Model)
			} else if !exists {
				return errQueueInvalid
			}
		}
		if action == "bind" || c.Device != visibleDevice(previous) || !exists {
			if strings.HasPrefix(c.Device, "usb://") {
				if action == "edit" || exists && !strings.HasPrefix(previous, "usb://") {
					return errQueueInvalid
				}
				devices, err := usbDevices(ctx)
				if err != nil {
					return err
				}
				if !validBinding(name, c.Device, existing, devices) {
					return errQueueInvalid
				}
			} else if action == "bind" || !networkDevice(c.Device) || exists && !networkDevice(previous) {
				return errQueueInvalid
			}
			args = append(args, "-v", c.Device)
		}
		// Never enable a queue on behalf of a rebind or restore.
		if exists && (action != "edit" || c.Device != visibleDevice(previous) || c.Model != "") {
			if err := run("cupsdisable", name); err != nil {
				return err
			}
		}
		return run("lpadmin", args...)
	}
	return errQueueInvalid
}

var swapPeerName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,126}$`)
var errSwapRollback = errors.New("USB swap rollback failed")

func swapQueuePorts(ctx context.Context, name string, c queueChange, existing map[string]string, devices []string) error {
	base, from := splitUSBPort(c.Previous)
	other, to := splitUSBPort(c.Device)
	if !swapPeerName.MatchString(c.Peer) || strings.EqualFold(name, c.Peer) ||
		existing[name] != c.Previous || existing[c.Peer] != c.Device ||
		base != other || from == "" || to == "" || from == to {
		return errQueueInvalid
	}
	// Both current bindings must be exclusive, including against unbound siblings.
	if !validBinding(name, c.Previous, existing, devices) || !validBinding(c.Peer, c.Device, existing, devices) {
		return errQueueInvalid
	}
	for _, uri := range []string{base, c.Previous, c.Device} {
		first := slices.Index(devices, uri)
		if first >= 0 && (uri == base || slices.Contains(devices[first+1:], uri)) {
			return errQueueInvalid
		}
	}
	for _, q := range []string{name, c.Peer} {
		if err := exec.CommandContext(ctx, "cupsdisable", q).Run(); err != nil {
			return err
		}
	}
	set := func(ctx context.Context, q, uri string) error {
		return exec.CommandContext(ctx, "lpadmin", "-p", q, "-v", uri).Run()
	}
	// A failed command may already have reached CUPS. Restore every attempted
	// write, even after the browser disconnects. Never resume either queue.
	err := set(ctx, name, c.Device)
	attemptedPeer := err == nil
	if attemptedPeer {
		err = set(ctx, c.Peer, c.Previous)
	}
	if err == nil {
		return nil
	}
	restore := func(q, uri string) error {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return set(recovery, q, uri)
	}
	var peerErr error
	if attemptedPeer {
		peerErr = restore(c.Peer, c.Device)
	}
	if restore(name, c.Previous) != nil || peerErr != nil {
		return errSwapRollback
	}
	return err
}

func isRawQueue(ctx context.Context, name string) bool {
	out, err := exec.CommandContext(ctx, "lpoptions", "-p", name, "-l").Output()
	return err != nil || len(out) == 0
}

// Close the submission window before the final job check. Restore the previous
// acceptance state on failure, including when the HTTP client disconnected.
func deleteIdleQueue(ctx context.Context, name string) error {
	printers, err := ipp.ListPrinters("localhost")
	if err != nil {
		return err
	}
	for _, p := range printers {
		if p.Name == name && p.Accepting != nil {
			return deleteCheckedQueue(ctx, name, *p.Accepting)
		}
	}
	return errQueueInvalid
}

func deleteCheckedQueue(ctx context.Context, name string, accepting bool) (err error) {
	if accepting {
		if err = exec.CommandContext(ctx, "cupsreject", name).Run(); err != nil {
			return err
		}
		defer func() {
			if err != nil {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if restoreErr := exec.CommandContext(cleanup, "cupsaccept", name).Run(); restoreErr != nil {
					err = restoreErr
				}
			}
		}()
	}
	jobs, err := exec.CommandContext(ctx, "lpstat", "-W", "not-completed", "-o", name).Output()
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(jobs))) > 0 {
		return errQueueJobs
	}
	return exec.CommandContext(ctx, "lpadmin", "-x", name).Run()
}
