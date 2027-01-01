//go:build !web_lite

package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
)

func TestPrintFontMatchesSource(t *testing.T) {
	want, err := os.ReadFile("assets/fonts/NotoSansSC.ttf")
	if err != nil {
		t.Fatal(err)
	}
	font, err := readPrintFont(printFontAssets)
	if err != nil || !bytes.Equal(font, want) {
		t.Fatal("embedded fallback differs from the browser font")
	}
	face, err := sfnt.Parse(want)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range "中文➔𠮟" {
		if glyph, err := face.GlyphIndex(nil, r); err != nil || glyph == 0 {
			t.Errorf("missing fallback glyph %U", r)
		}
	}
}

func TestReadPrintFont(t *testing.T) {
	const name = "dist/docconvert/NotoSansSC.ttf"
	assets := fstest.MapFS{name: {Data: goregular.TTF}}
	font, err := readPrintFont(assets)
	if err != nil || !bytes.Equal(font, goregular.TTF) {
		t.Fatalf("uncompressed font: %v", err)
	}
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	if _, err := w.Write(gobold.TTF); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	assets[name+".gz"] = &fstest.MapFile{Data: packed.Bytes()}
	font, err = readPrintFont(assets)
	if err != nil || !bytes.Equal(font, gobold.TTF) {
		t.Fatalf("packed font: %v", err)
	}
	packed.Truncate(packed.Len() - 1)
	assets[name+".gz"].Data = packed.Bytes()
	if _, err := readPrintFont(assets); err == nil {
		t.Fatal("accepted truncated gzip")
	}
}

func TestNativeDOCXFonts(t *testing.T) {
	uploads, system := t.TempDir(), t.TempDir()
	dir := filepath.Join(system, "truetype")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.ttf"), gobold.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	resolve := newFontCatalogs(uploads, []string{system}).resolver()
	if !bytes.Equal(resolve("go", "Bold"), gobold.TTF) {
		t.Fatal("missing system font")
	}
	if resolve("../system", "Regular") != nil {
		t.Fatal("unknown family must fall back")
	}
	if err := os.WriteFile(filepath.Join(uploads, "custom.ttf"), goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	resolve = newFontCatalogs(uploads, []string{system}).resolver()
	if !bytes.Equal(resolve("go", "Bold"), goregular.TTF) {
		t.Fatal("uploaded family must take precedence")
	}
}

// Exercise the file-based entry point. Passing ".docx" straight to a
// resolver switch expecting "docx" used to skip the entire font catalog.
func TestDOCXConversionUsesUploadedFont(t *testing.T) {
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
		<w:body><w:p><w:r><w:rPr><w:rFonts w:ascii="Go Mono" w:hAnsi="Go Mono"/></w:rPr>
		<w:t>Fixed width text</w:t></w:r></w:p></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.DOCX")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	uploads := t.TempDir()
	previous := nativeFonts
	t.Cleanup(func() { nativeFonts = previous })
	convert := func() []string {
		t.Helper()
		nativeFonts = &nativeFontSet{
			fontCatalogs: newFontCatalogs(uploads, nil),
			regular:      func() []byte { return goregular.TTF },
		}
		_, cleanup, missing, err := convertOfficeToPDFWithFonts(t.Context(), path, "report.DOCX", nil)
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		return missing
	}
	if missing := convert(); !slices.Contains(missing, "Go Mono") {
		t.Fatalf("missing fonts before upload = %v, want Go Mono", missing)
	}
	if err := os.WriteFile(filepath.Join(uploads, "custom.ttf"), gomono.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	if missing := convert(); slices.Contains(missing, "Go Mono") {
		t.Fatalf("uploaded font still reported missing: %v", missing)
	}
}

func TestSystemPrintFont(t *testing.T) {
	path := filepath.Join(t.TempDir(), "system.ttf")
	if err := os.WriteFile(path, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(systemPrintFont(path), goregular.TTF) {
		t.Fatal("cannot select a system TrueType font")
	}
	if err := os.WriteFile(path, []byte{0, 1, 0, 0}, 0600); err != nil {
		t.Fatal(err)
	}
	if systemPrintFont(path) != nil || systemPrintFont("relative.ttf") != nil {
		t.Fatal("invalid fallback should be ignored")
	}
}

func TestPrintFontPrefersUploadedChineseFace(t *testing.T) {
	t.Setenv("PRINT_FONT_PATH", "")
	dir := t.TempDir()
	data, err := os.ReadFile("assets/fonts/NotoSansSC.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "uploaded.ttf"), data, 0600); err != nil {
		t.Fatal(err)
	}
	catalogs := newFontCatalogs(dir, nil)
	if !bytes.Equal(catalogs.uploads().chineseFont(), data) {
		t.Fatal("uploaded Chinese font not recognized")
	}
}

func TestDOCXGlyphRetryUsesUnrelatedUploadedFamily(t *testing.T) {
	dir := t.TempDir()
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	part, err := archive.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>中文中文</w:t></w:r></w:p></w:body></w:document>`)); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "glyphs.docx")
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	previous := nativeFonts
	t.Cleanup(func() { nativeFonts = previous })
	convert := func() string {
		t.Helper()
		nativeFonts = &nativeFontSet{fontCatalogs: newFontCatalogs(dir, nil), regular: func() []byte { return goregular.TTF }}
		var missing string
		_, cleanup, _, err := convertOfficeWithReport(t.Context(), path, "glyphs.docx", nil, func(s string) { missing = s })
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		return missing
	}
	if got := convert(); got != "中文" {
		t.Fatalf("initial missing glyphs = %q", got)
	}
	extra, err := os.ReadFile("assets/fonts/NotoSansSC.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.ttf"), extra, 0600); err != nil {
		t.Fatal(err)
	}
	if got := convert(); got != "" {
		t.Fatalf("after installing fallback: %q", got)
	}
}
