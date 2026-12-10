package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestValidasiInput(t *testing.T) {
	h := newMuxWithStore(newStore(""))
	for _, body := range []string{
		`{"id":"a/b","nama":"X","kategori":"aset"}`,
		`{"id":" 1","nama":"X","kategori":"aset"}`,
		`{"id":"` + strings.Repeat("1", 33) + `","nama":"X","kategori":"aset"}`,
		`{"id":"1","nama":"` + strings.Repeat("a", 101) + `","kategori":"aset"}`,
		`{"id":"1","nama":"X","kategori":"aset","extra":1}`,
		`{"id":"1","nama":"X","kategori":"aset"} {}`,
	} {
		if rec := do(h, "POST", "/api/akun", body); rec.Code != 400 {
			t.Fatalf("expected 400 untuk %.60s, got %d", body, rec.Code)
		}
	}
	if rec := do(h, "PUT", "/api/settings", `{"mata_uang":"€€","bulan_awal_fiskal":1}`); rec.Code != 400 {
		t.Fatalf("expected 400 mata_uang, got %d", rec.Code)
	}
	if rec := do(h, "PUT", "/api/settings", `{"nama_usaha":"`+strings.Repeat("a", 201)+`","mata_uang":"IDR","bulan_awal_fiskal":1}`); rec.Code != 400 {
		t.Fatalf("expected 400 nama_usaha, got %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/akun", `{"id":"1","nama":"`+strings.Repeat("a", maxBody)+`","kategori":"aset"}`); rec.Code != 413 {
		t.Fatalf("expected 413, got %d", rec.Code)
	}
}

func TestBatasJumlahAkun(t *testing.T) {
	st := newStore("")
	for i := 0; i < maxAkun; i++ {
		st.data.Akun = append(st.data.Akun, Akun{ID: strconv.Itoa(i), Nama: "n", Kategori: "aset"})
	}
	h := newMuxWithStore(st)
	if rec := do(h, "POST", "/api/akun", `{"id":"baru","nama":"X","kategori":"aset"}`); rec.Code != 422 {
		t.Fatalf("expected 422, got %d", rec.Code)
	}
}

func TestFileRusakTidakDitimpa(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "pembukuan.json")
	if err := os.WriteFile(p, []byte("{rusak"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newMuxWithStore(newStore(dir))
	if rec := do(h, "POST", "/api/akun", `{"id":"1","nama":"X","kategori":"aset"}`); rec.Code != 500 {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if b, _ := os.ReadFile(p); string(b) != "{rusak" {
		t.Fatalf("file ditimpa: %s", b)
	}
}

func TestGagalSimpanMembalas500(t *testing.T) {
	dir := t.TempDir()
	st := newStore(dir)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	h := newMuxWithStore(st)
	if rec := do(h, "POST", "/api/akun", `{"id":"1","nama":"X","kategori":"aset"}`); rec.Code != 500 {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	if rec := do(h, "GET", "/api/akun", ""); strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("state berubah meski gagal simpan: %s", rec.Body.String())
	}
}

func TestIzinFile(t *testing.T) {
	dir := t.TempDir()
	h := newMuxWithStore(newStore(dir))
	do(h, "POST", "/api/akun", `{"id":"1","nama":"X","kategori":"aset"}`)
	fi, err := os.Stat(filepath.Join(dir, "pembukuan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("izin file %v", fi.Mode().Perm())
	}
}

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
