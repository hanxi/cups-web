package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestM7650DriverMatch(t *testing.T) {
	for _, model := range []string{"Lenovo M7650DNF", "联想 M7650DNF", "m7650dnf"} {
		d := matchDriverForPrinter(model)
		if d == nil || d.Name != "m7650dnf" || d.NeedCompile || !driverSupportsArch(*d, "amd64") ||
			!driverSupportsArch(*d, "arm64") || driverSupportsArch(*d, "armhf") {
			t.Fatalf("driver for %q: %+v", model, d)
		}
	}
	for _, model := range []string{"Lenovo M7650DN", "Lenovo M7650DNF2", "Brother MFC-7460DN"} {
		if d := matchDriverForPrinter(model); d != nil && d.Name == "m7650dnf" {
			t.Fatalf("unexpected driver match for %q", model)
		}
	}
}

func TestM7650Devices(t *testing.T) {
	dir := t.TempDir()
	queues := map[string]string{
		"office":  "socket://192.0.2.12:9100",
		"copy":    "ipp://192.0.2.12/ipp/print",
		"lpd":     "lpd://192.0.2.13/print",
		"v6":      "ipps://[2001:db8::1]/ipp/print",
		"usb":     "usb://192.0.2.14/M7650DNF",
		"generic": "socket://192.0.2.15",
		"missing": "socket://192.0.2.16",
		"host":    "socket://printer.local:9100",
		"invalid": "socket://[bad",
	}
	for queue := range queues {
		if queue == "missing" {
			continue
		}
		filter := "rastertobrlaser-m7650"
		if queue == "generic" {
			filter = "rastertobrlaser"
		}
		data := "*cupsFilter: \"application/vnd.cups-raster 33 " + filter + "\"\n"
		if err := os.WriteFile(filepath.Join(dir, queue+".ppd"), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}

	devices := m7650Devices(queues, dir, "192.0.2.13, ::ffff:192.0.2.12, 192.0.2.17,invalid,0.0.0.0,127.0.0.1")
	var got []string
	for _, device := range devices {
		got = append(got, device.Name)
	}
	want := []string{"m7650dnf:net:192.0.2.12", "m7650dnf:net:192.0.2.13", "m7650dnf:net:192.0.2.17", "m7650dnf:net:2001:db8::1"}
	if !slices.Equal(got, want) {
		t.Fatalf("devices = %v, want %v", got, want)
	}
}

func TestM7650AlongsideSANE(t *testing.T) {
	t.Setenv("CUPS_WEB_DEPLOYMENT", "")
	t.Setenv("M7650DNF_SCAN_HOSTS", "192.0.2.12")
	tools := newFakeScanTools(t)
	writeFakeTool(t, filepath.Join(tools.dir, "lpstat"), "exit 1")
	fakeM7650Binary(t, `
[ "$1" = --host ] && [ "$2" = 192.0.2.12 ] || exit 1
if [ "$3" = --info ]; then exit 0; fi
for arg do out="$arg"; done
printf '%%PDF' > "$out"
`)
	const device = m7650Prefix + "192.0.2.12"
	devices, _, err := listScanDevices(t.Context())
	if err != nil || !scanDeviceExists(devices, "fake:flatbed") || !scanDeviceExists(devices, device) {
		t.Fatalf("devices = %v, err = %v", devices, err)
	}
	opts, _, err := listScanOptions(t.Context(), device)
	if err != nil || !scanSupportsNativeFormat(opts, "pdf") || !slices.Equal(opts["format"].ADFValues, []string{"pdf"}) {
		t.Fatalf("options = %v, err = %v", opts, err)
	}
	if ok, detail, err := probeScanDevice(t.Context(), device); !ok || err != nil {
		t.Fatalf("probe: %s, %v", detail, err)
	}
	out := filepath.Join(t.TempDir(), "output.pdf")
	if n, err := runScanPipeline(t.Context(), &scanBuffer{}, device, "Gray", 300, "ADF", "pdf", out); err != nil || n != 4 {
		t.Fatalf("scan: size=%d error=%v", n, err)
	}
	writeFakeTool(t, filepath.Join(tools.dir, "scanimage"), "echo 'No scanners were identified.'")
	devices, _, err = listScanDevices(t.Context())
	if err != nil || len(devices) != 1 || devices[0].Name != device {
		t.Fatalf("no SANE devices: %v, %v", devices, err)
	}
	if err := os.Remove(m7650Binary); err != nil {
		t.Fatal(err)
	}
	devices, _, err = listScanDevices(t.Context())
	if err != nil || len(devices) != 0 {
		t.Fatalf("after uninstall: %v, %v", devices, err)
	}
}
