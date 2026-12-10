package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestSettings(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	mux := newMux()

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mata_uang":"IDR"`) {
		t.Fatalf("unexpected default: %d %s", rec.Code, rec.Body.String())
	}

	body := `{"nama_usaha":" Toko A ","mata_uang":"USD","bulan_awal_tahun_fiskal":4}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// instance baru harus membaca data yang tersimpan
	rec = httptest.NewRecorder()
	newMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if !strings.Contains(rec.Body.String(), `"nama_usaha":"Toko A"`) || !strings.Contains(rec.Body.String(), `"bulan_awal_tahun_fiskal":4`) {
		t.Fatalf("settings not persisted: %s", rec.Body.String())
	}
}

func TestSettingsInvalid(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	for _, body := range []string{
		`{bad`,
		`{"nama_usaha":"x","mata_uang":"XXX","bulan_awal_tahun_fiskal":1}`,
		`{"nama_usaha":"x","mata_uang":"IDR","bulan_awal_tahun_fiskal":13}`,
	} {
		rec := httptest.NewRecorder()
		newMux().ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q: expected 400, got %d", body, rec.Code)
		}
	}
}

func TestSettingsPage(t *testing.T) {
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/pengaturan.html", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pengaturan") {
		t.Fatalf("unexpected: %d", rec.Code)
	}
}

func TestIndex(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Website Pembukuan") {
		t.Fatalf("expected title in body, got %s", rec.Body.String())
	}
}
