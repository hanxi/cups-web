package main

import "testing"

func TestUSBPortSelection(t *testing.T) {
	const base = "usb://TSC%20Inc/TTP-244?serial=000001&interface=1"
	const a = base + "&port=1-2.1"
	const b = base + "&port=1-2.2"
	for _, tc := range []struct {
		name        string
		devices     []string
		queue, want string
		required    bool
	}{
		{"single", []string{a}, "", base, false},
		{"duplicate", []string{a, b}, "", a, true},
		{"offline sibling", []string{a}, b, a, true},
		{"bound", []string{a}, a, a, true},
		{"legacy", []string{a}, base, base, false},
		{"ambiguous legacy", []string{a, b}, base, a, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var devices []DetectedPrinter
			for _, uri := range tc.devices {
				devices = append(devices, DetectedPrinter{DeviceURI: uri})
			}
			configureUSBPorts(devices, map[string]string{"old": tc.queue})
			p := devices[0]
			if p.DeviceURI != tc.want || p.USBPortRequired != tc.required || p.USBPortURI != a || p.USBPort != "1-2.1" || (p.LegacyUSBQueue == "old") != (tc.queue == base && tc.required) {
				t.Fatalf("%+v", p)
			}
			if len(devices) > 1 && devices[1].DeviceURI != b {
				t.Fatal("second port lost")
			}
		})
	}
	for _, uri := range []string{base, "ipp://host/?serial=1&port=1-2", base + "&port=bad", base + "&port=1-2&other=3"} {
		if got, port := splitUSBPort(uri); got != uri || port != "" {
			t.Fatalf("unexpected rewrite of %s", uri)
		}
	}
}

func TestUSBMissingPortWithSibling(t *testing.T) {
	const base = "usb://TSC/TTP?serial=000001"
	const portURI = base + "&port=1-2.1"
	printers := parseLpinfoDevices("Device: uri = " + base + "\nDevice: uri = " + portURI + "\n")
	configureUSBPorts(printers, nil)
	if len(printers) != 2 || !printers[0].USBPortRequired || printers[0].USBPortURI != "" || !printers[1].USBPortRequired || printers[1].DeviceURI != portURI {
		t.Fatalf("ambiguous device exposed as unbound: %+v", printers)
	}
}
