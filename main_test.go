package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGetDocumentID(t *testing.T) {
	got := GetDocumentID([]byte("fantasy-maps"))
	// SHA-256 produces a 64-character lowercase hex string.
	if len(got) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %d (%q)", len(got), got)
	}
	if again := GetDocumentID([]byte("fantasy-maps")); again != got {
		t.Errorf("expected deterministic digest, got %q then %q", got, again)
	}
}

func TestSanitizeDisplayName(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"dungeon.jpg", "dungeon.jpg"},
		{"../../etc/passwd", "passwd"},
		{`..\..\evil\map.png`, "map.png"},
		{"   ", "map"},
		{"..", "map"},
		{"/", "map"},
	}
	for _, tc := range cases {
		if got := sanitizeDisplayName(tc.raw); got != tc.want {
			t.Errorf("sanitizeDisplayName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestValidateImageUpload(t *testing.T) {
	jpg, err := os.ReadFile("testdata/test_map.jpg")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	if ct, ext, err := validateImageUpload("nested/path/battle.JPG", jpg); err != nil {
		t.Errorf("expected valid JPEG, got err: %v", err)
	} else if ct != "image/jpeg" || ext != ".jpg" {
		t.Errorf("got (%q, %q), want (image/jpeg, .jpg)", ct, ext)
	}

	if _, _, err := validateImageUpload("spoof.png", jpg); err == nil {
		t.Error("expected error when extension disagrees with JPEG magic bytes")
	}

	if _, _, err := validateImageUpload("script.jpg", []byte("<html><script>alert(1)</script></html>")); err == nil {
		t.Error("expected error for HTML disguised as .jpg")
	}

	if _, _, err := validateImageUpload("empty.jpg", nil); err == nil {
		t.Error("expected error for empty upload")
	}
}

func TestConfigEndpointAndSecurityHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := appConfig{
		Firebase: firebaseWebConfig{ProjectID: "demo-project"},
	}
	router := newRouter(cfg, "html/*")

	req := httptest.NewRequest(http.MethodGet, "/config.json", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /config.json status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	var out firebaseWebConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode config.json: %v", err)
	}
	if out.ProjectID != "demo-project" {
		t.Errorf("projectId = %q, want demo-project", out.ProjectID)
	}
}
