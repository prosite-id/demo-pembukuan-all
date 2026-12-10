package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSettings(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))

	rec := do(h, "GET", "/api/settings", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"mata_uang":"IDR"`) {
		t.Fatalf("default salah: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(h, "PUT", "/api/settings", `{"nama_usaha":"Toko A","mata_uang":"usd","bulan_awal_fiskal":4}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"USD"`) {
		t.Fatalf("PUT gagal: %d %s", rec.Code, rec.Body.String())
	}
	if rec = do(h, "PUT", "/api/settings", `{"mata_uang":"IDR","bulan_awal_fiskal":13}`); rec.Code != 400 {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if rec = do(h, "PUT", "/api/settings", `{"mata_uang":"RP","bulan_awal_fiskal":1}`); rec.Code != 400 {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestSettingsPersist(t *testing.T) {
	dir := t.TempDir()
	do(newMuxWithStore(newStore(dir)), "PUT", "/api/settings", `{"nama_usaha":"X","mata_uang":"IDR","bulan_awal_fiskal":2}`)
	rec := do(newMuxWithStore(newStore(dir)), "GET", "/api/settings", "")
	if !strings.Contains(rec.Body.String(), `"nama_usaha":"X"`) {
		t.Fatalf("data tidak tersimpan: %s", rec.Body.String())
	}
}

func TestAkunCRUD(t *testing.T) {
	h := newMuxWithStore(newStore(""))

	if rec := do(h, "POST", "/api/akun", `{"id":"1-100","nama":"Kas","kategori":"aset"}`); rec.Code != 201 {
		t.Fatalf("POST: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(h, "POST", "/api/akun", `{"id":"1-100","nama":"Kas","kategori":"aset"}`); rec.Code != 409 {
		t.Fatalf("expected 409, got %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/akun", `{"id":"9","nama":"","kategori":"aset"}`); rec.Code != 400 {
		t.Fatalf("expected 400 nama kosong, got %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/akun", `{"id":"9","nama":"Z","kategori":"lain"}`); rec.Code != 400 {
		t.Fatalf("expected 400 kategori, got %d", rec.Code)
	}
	if rec := do(h, "PUT", "/api/akun/1-100", `{"nama":"Kas Besar","kategori":"aset"}`); rec.Code != 200 {
		t.Fatalf("PUT: %d", rec.Code)
	}
	rec := do(h, "GET", "/api/akun", "")
	if !strings.Contains(rec.Body.String(), "Kas Besar") {
		t.Fatalf("GET: %s", rec.Body.String())
	}
	if rec := do(h, "PUT", "/api/akun/nope", `{"nama":"a","kategori":"aset"}`); rec.Code != 404 {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/akun/1-100", ""); rec.Code != 204 {
		t.Fatalf("DELETE: %d", rec.Code)
	}
	if rec := do(h, "DELETE", "/api/akun/1-100", ""); rec.Code != 404 {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/akun", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("expected [], got %s", rec.Body.String())
	}
}
