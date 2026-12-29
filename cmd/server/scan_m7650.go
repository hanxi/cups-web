package main

import (
	"bufio"
	"context"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
)

const m7650Prefix = "m7650dnf:net:"

var (
	m7650Binary      = "/usr/lib/cups/m7650dnf/brscan"
	m7650Resolutions = []string{"100", "150", "200", "300", "600", "1200"}
)

// Only the local CUPS process (or its Agent) discovers these devices. Keep
// scanimage untouched and never take a destination address from a job field.
func listM7650Devices(ctx context.Context) []ScanDevice {
	if info, err := os.Stat(m7650Binary); err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return nil
	}
	queues, _ := listExistingQueues(ctx)
	return m7650Devices(queues, "/etc/cups/ppd", os.Getenv("M7650DNF_SCAN_HOSTS"))
}

func m7650Devices(queues map[string]string, ppdDir, extra string) []ScanDevice {
	hosts := strings.Split(extra, ",")
	for queue, uri := range queues {
		u, err := url.Parse(uri)
		if err != nil || u.User != nil || u.Hostname() == "" {
			continue
		}
		switch u.Scheme {
		case "socket", "ipp", "ipps", "lpd":
			if usesM7650Filter(ppdDir, queue) {
				hosts = append(hosts, u.Hostname())
			}
		}
	}

	// Canonical names keep the device lock shared across multiple queues.
	var names []string
	for _, host := range hosts {
		ip, err := netip.ParseAddr(strings.TrimSpace(host))
		if err == nil && ip.Zone() == "" && ip.Unmap().IsGlobalUnicast() {
			names = append(names, m7650Prefix+ip.Unmap().String())
		}
	}
	slices.Sort(names)
	var devices []ScanDevice
	for _, name := range slices.Compact(names) {
		devices = append(devices, ScanDevice{Name: name, Vendor: "Lenovo", Model: "M7650DNF", Kind: "scanner"})
	}
	return devices
}

// Match the actual filter in the active queue PPD, independent of queue name.
func usesM7650Filter(dir, queue string) bool {
	file, err := os.OpenInRoot(dir, queue+".ppd")
	if err != nil {
		return false
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		if value, ok := strings.CutPrefix(lines.Text(), "*cupsFilter:"); ok {
			fields := strings.Fields(strings.Trim(strings.TrimSpace(value), `"`))
			if len(fields) == 3 && fields[2] == "rastertobrlaser-m7650" {
				return true
			}
		}
	}
	return false
}

func m7650Options() map[string]ScanOption {
	return map[string]ScanOption{
		"mode":       {Name: "mode", Type: "list", Values: []string{"Color", "Gray", "Lineart"}, Default: "Color"},
		"resolution": {Name: "resolution", Type: "list", Values: m7650Resolutions, Unit: "dpi", Default: "300"},
		"source":     {Name: "source", Type: "list", Values: []string{"Flatbed", "ADF"}, Default: "Flatbed"},
		"format":     {Name: "format", Type: "list", Values: []string{"png", "jpeg", "pdf"}, Default: "png", ADFValues: []string{"pdf"}},
	}
}
