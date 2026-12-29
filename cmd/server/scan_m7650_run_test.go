package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeM7650Binary(t *testing.T, body string) {
	t.Helper()
	old := m7650Binary
	t.Cleanup(func() { m7650Binary = old })
	m7650Binary = filepath.Join(t.TempDir(), "brscan")
	writeFakeTool(t, m7650Binary, body)
}

func TestM7650Scan(t *testing.T) {
	fakeM7650Binary(t, `
echo "$*" >&2
for arg do out="$arg"; done
case "$out" in
  *.pdf) printf '%%PDF-native' > "$out" ;;
  *.jpeg) cat "$FIXTURES/color.jpeg" > "$out" ;;
  *.png) cat "$FIXTURES/gray.png" > "$out" ;;
  *) exit 1 ;;
esac
`)
	fixtures := t.TempDir()
	t.Setenv("FIXTURES", fixtures)
	var color, gray bytes.Buffer
	if err := jpeg.Encode(&color, image.NewRGBA(image.Rect(0, 0, 10, 20)), nil); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&gray, image.NewGray(image.Rect(0, 0, 10, 20))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtures, "color.jpeg"), color.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtures, "gray.png"), gray.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		mode, source, format, args, native string
	}{
		{"Color", "", "png", "color -r 300 --flatbed", "jpeg"},
		{"Color", "Flatbed", "jpeg", "color -r 300 --flatbed", "jpeg"},
		{"Lineart", "Flatbed", "jpeg", "bw -r 300 --flatbed", "png"},
		{"Gray", "Flatbed", "png", "gray -r 300 --flatbed", "png"},
		{"Gray", "Flatbed", "pdf", "gray -r 300 --flatbed", "pdf"},
		{"Color", "ADF", "pdf", "color -r 300 --adf", "pdf"},
	} {
		t.Run(tc.mode+tc.source+tc.format, func(t *testing.T) {
			logs := &scanBuffer{}
			out := filepath.Join(t.TempDir(), "scan."+tc.format)
			if err := runM7650Scan(t.Context(), logs, "192.0.2.15", tc.mode, 300, tc.source, tc.format, out); err != nil {
				t.Fatal(err)
			}
			args := strings.TrimSpace(logs.String())
			if !strings.HasPrefix(args, "--host 192.0.2.15 -m "+tc.args+" ") || !strings.HasSuffix(args, "."+tc.native) {
				t.Fatalf("brscan args = %q", args)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if tc.format == "pdf" {
				if string(data) != "%PDF-native" {
					t.Fatal("expected brscan PDF")
				}
				return
			}
			if _, format, err := image.Decode(bytes.NewReader(data)); err != nil || format != tc.format {
				t.Fatalf("format = %s, err = %v", format, err)
			}
			if tc.native == tc.format && !bytes.Equal(data, color.Bytes()) && !bytes.Equal(data, gray.Bytes()) {
				t.Fatal("native image was re-encoded")
			}
		})
	}
}

func TestM7650ScanRejectsUnsupportedOptions(t *testing.T) {
	fakeM7650Binary(t, "echo called >&2")
	for _, tc := range []struct {
		mode, source, format string
		dpi                  int
	}{
		{"Color", "ADF", "png", 300},
		{"Color", "--open", "pdf", 300},
		{"Color", "", "tif", 300},
		{"other", "", "pdf", 300},
		{"Color", "", "pdf", 301},
	} {
		logs := &scanBuffer{}
		out := filepath.Join(t.TempDir(), "scan")
		if err := runM7650Scan(t.Context(), logs, "192.0.2.15", tc.mode, tc.dpi, tc.source, tc.format, out); err == nil || logs.String() != "" {
			t.Fatalf("invalid options accepted: %+v", tc)
		}
	}
}

func TestM7650ScanCancel(t *testing.T) {
	fakeM7650Binary(t, `
for arg do out="$arg"; done
echo partial > "$out.part1"
echo ready >&2
exec sleep 30
`)
	dir := t.TempDir()
	logs := &scanBuffer{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runM7650Scan(ctx, logs, "192.0.2.15", "Gray", 300, "ADF", "pdf", filepath.Join(dir, "scan.pdf"))
	}()
	for logs.String() == "" && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel returned %v, logs = %q", err, logs.String())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("partial scan files left after cancellation: %v, %v", entries, err)
	}
}

func TestM7650FailedRescanPreservesPreviousPage(t *testing.T) {
	fakeM7650Binary(t, `
for arg do out="$arg"; done
echo broken-jpeg > "$out"
`)
	dir := t.TempDir()
	out := filepath.Join(dir, "page.png")
	if err := os.WriteFile(out, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runM7650Scan(t.Context(), &scanBuffer{}, "192.0.2.15", "Color", 300, "Flatbed", "png", out); err == nil {
		t.Fatal("invalid JPEG accepted")
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "previous" {
		t.Fatalf("previous page changed: %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("partial files left after conversion failure: %v, %v", entries, err)
	}
}
