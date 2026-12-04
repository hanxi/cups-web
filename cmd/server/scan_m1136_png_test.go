package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRepairM1136ScanPNG(t *testing.T) {
	const width, height, dpi = 5, 32, 300
	const rowBytes = 1 + width*3
	raster := make([]byte, (height+1)*rowBytes)
	for row := range height + 1 {
		for x := range width {
			offset := row*rowBytes + 1 + x*3
			raster[offset] = byte(row)
			raster[offset+1] = byte(x)
			raster[offset+2] = 128
		}
	}

	tests := []struct {
		name         string
		available    int
		noZlibEnd    bool
		corruptChunk bool
		wantTrimmed  int64
		wantError    bool
	}{
		{name: "valid", available: height * rowBytes},
		{name: "short stream with partial row", available: (height-6)*rowBytes + 4, noZlibEnd: true, wantTrimmed: 6},
		{name: "short stream with valid zlib end", available: (height - 1) * rowBytes, wantTrimmed: 1},
		{name: "more than 1 mm missing", available: (height - 12) * rowBytes, noZlibEnd: true, wantError: true},
		{name: "extra pixels", available: (height + 1) * rowBytes, wantError: true},
		{name: "invalid chunk CRC", available: (height-6)*rowBytes + 4, noZlibEnd: true, corruptChunk: true, wantError: true},
	}

	// 300 dpi in pixels per metre, with PNG's metric unit flag.
	density := []byte{0, 0, 0x2e, 0x23, 0, 0, 0x2e, 0x23, 1}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := testScanPNG(t, width, height, raster[:tt.available], density, tt.noZlibEnd)
			if tt.corruptChunk {
				input[bytes.Index(input, []byte("IDAT"))+4] ^= 0xff
			}
			path := filepath.Join(t.TempDir(), "scan.png")
			if err := os.WriteFile(path, input, 0600); err != nil {
				t.Fatal(err)
			}
			trimmed, err := repairM1136ScanPNG(t.Context(), path, dpi)
			if (err != nil) != tt.wantError || trimmed != tt.wantTrimmed {
				t.Fatalf("trimmed = %d, err = %v; want %d, error = %t", trimmed, err, tt.wantTrimmed, tt.wantError)
			}
			output, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantTrimmed == 0 && !bytes.Equal(output, input) {
				t.Fatal("unrepaired file changed")
			}
			if tt.wantError {
				return
			}
			decoded, err := png.Decode(bytes.NewReader(output))
			if err != nil {
				t.Fatalf("cannot decode PNG: %v", err)
			}
			wantHeight := height - int(tt.wantTrimmed)
			if decoded.Bounds() != image.Rect(0, 0, width, wantHeight) {
				t.Fatalf("PNG bounds = %v, want %dx%d", decoded.Bounds(), width, wantHeight)
			}
			if !bytes.Contains(output, append([]byte("pHYs"), density...)) {
				t.Fatal("PNG density not preserved")
			}
			for y := range wantHeight {
				for x := range width {
					want := color.RGBA{R: byte(y), G: byte(x), B: 128, A: 255}
					if got := decoded.At(x, y); got != want {
						t.Fatalf("pixel (%d, %d) = %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

func testScanPNG(t *testing.T, width, height uint32, raster, density []byte, noZlibEnd bool) []byte {
	t.Helper()
	var compressed bytes.Buffer
	encoder := zlib.NewWriter(&compressed)
	if _, err := encoder.Write(raster); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Flush(); err != nil {
		t.Fatal(err)
	}
	flushed := compressed.Len()
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	data := compressed.Bytes()
	if noZlibEnd {
		data = data[:flushed]
	}

	var pngFile bytes.Buffer
	pngFile.WriteString(scanPNGSignature)
	header := [13]byte{8: 8, 9: 2}
	binary.BigEndian.PutUint32(header[0:4], width)
	binary.BigEndian.PutUint32(header[4:8], height)
	for _, chunk := range []struct {
		kind string
		data []byte
	}{
		{"IHDR", header[:]},
		{"pHYs", density},
		{"IDAT", data[:len(data)/2]},
		{"IDAT", data[len(data)/2:]},
		{"IEND", nil},
	} {
		if err := writeScanPNGChunk(&pngFile, chunk.kind, chunk.data); err != nil {
			t.Fatal(err)
		}
	}
	return pngFile.Bytes()
}
