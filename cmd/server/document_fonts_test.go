package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"cups-web/internal/auth"
	"github.com/gorilla/mux"
	"golang.org/x/image/font/gofont/goregular"
)

func TestSharedDocumentFonts(t *testing.T) {
	previous := fontDir
	fontDir = t.TempDir()
	t.Cleanup(func() { fontDir = previous })
	if err := os.WriteFile(filepath.Join(fontDir, "workspace.ttf"), goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}

	request := func(username, name string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/document-fonts", nil)
		req = req.WithContext(auth.WithSession(req.Context(), auth.Session{Username: username}))
		if name != "" {
			req = mux.SetURLVars(req, map[string]string{"name": name})
		}
		response := httptest.NewRecorder()
		documentFontsHandler(response, req)
		return response
	}
	t.Setenv("DOCX_SHARE_UPLOADED_FONTS", "false")
	if response := request("alice", "workspace.ttf"); response.Code != http.StatusNotFound {
		t.Fatalf("disabled font response = %d", response.Code)
	}
	t.Setenv("DOCX_SHARE_UPLOADED_FONTS", "true")
	if response := request("guest", "workspace.ttf"); response.Code != http.StatusForbidden {
		t.Fatalf("guest font response = %d", response.Code)
	}
	if response := request("alice", "../workspace.ttf"); response.Code != http.StatusNotFound {
		t.Fatalf("outside font response = %d", response.Code)
	}
	if response := request("alice", ""); response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("workspace.ttf")) {
		t.Fatalf("catalog = %d %s", response.Code, response.Body.String())
	}
	if response := request("alice", "workspace.ttf"); response.Code != http.StatusOK || response.Header().Get("Content-Type") != "font/ttf" || !bytes.Equal(response.Body.Bytes(), goregular.TTF) {
		t.Fatalf("served font = %d, %s", response.Code, response.Header().Get("Content-Type"))
	}
}

func TestSharedCollectionFace(t *testing.T) {
	previous := fontDir
	fontDir = t.TempDir()
	t.Cleanup(func() { fontDir = previous })
	t.Setenv("DOCX_SHARE_UPLOADED_FONTS", "true")
	data := buildTTC(t, goregular.TTF, 2)
	if err := os.WriteFile(filepath.Join(fontDir, "collection.ttc"), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		face   string
		status int
	}{{"1", 200}, {"2", 404}, {"-1", 404}, {"x", 404}} {
		req := httptest.NewRequest(http.MethodGet, "/api/document-fonts/collection.ttc?face="+tc.face, nil)
		req = req.WithContext(auth.WithSession(req.Context(), auth.Session{Username: "alice"}))
		req = mux.SetURLVars(req, map[string]string{"name": "collection.ttc"})
		response := httptest.NewRecorder()
		documentFontsHandler(response, req)
		if response.Code != tc.status {
			t.Fatalf("face %s: got %d", tc.face, response.Code)
		}
		if tc.status == 200 {
			expected, err := extractFontFace(data, 1)
			if err != nil || !bytes.Equal(response.Body.Bytes(), expected) {
				t.Fatal("did not receive the selected standalone face")
			}
		}
	}
}
