package main

import (
	"regexp"
	"strings"
)

// Match only the suffix emitted by our libusb backend. Don't decode or
// re-encode the URI: CUPS escapes manufacturer names in the host component.
var usbPortSuffix = regexp.MustCompile(`&port=([0-9]+-[0-9]+(\.[0-9]+){0,6})$`)

func splitUSBPort(uri string) (string, string) {
	if strings.HasPrefix(uri, "usb://") && strings.Contains(uri, "?serial=") {
		if match := usbPortSuffix.FindStringSubmatch(uri); match != nil {
			return strings.TrimSuffix(uri, match[0]), match[1]
		}
	}
	return uri, ""
}

// A configured sibling still matters when only one printer is online.
func configureUSBPorts(printers []DetectedPrinter, queues map[string]string) {
	counts := map[string]int{}
	bound := map[string]bool{}
	for i := range printers {
		base, _ := splitUSBPort(printers[i].DeviceURI)
		if strings.HasPrefix(base, "usb://") {
			counts[base]++
		}
	}
	for _, uri := range queues {
		base, port := splitUSBPort(uri)
		if port != "" {
			bound[base] = true
		}
	}
	for i := range printers {
		p := &printers[i]
		base, port := splitUSBPort(p.DeviceURI)
		p.USBPortRequired = counts[base] > 1 || bound[base]
		if port == "" {
			continue
		}
		p.USBPort = port
		p.USBPortURI = p.DeviceURI
		if p.USBPortRequired {
			p.LegacyUSBQueue = findQueueByURI(queues, base)
		} else {
			p.DeviceURI = base
		}
	}
}
