package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	newMux(newMemStore()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func doJSON(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doType(t, h, method, path, body, "application/json")
}

func doType(t *testing.T, h http.Handler, method, path, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const validBody = `{"tanggal":"2026-12-01","jenis":"pemasukan","kategori":"Penjualan","keterangan":"Penjualan harian","jumlah":150000}`

func mustStore(t *testing.T, dir string) *store {
	t.Helper()
	s, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTransaksiCreateAndList(t *testing.T) {
	h := newMux(newMemStore())

	rec := doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created Transaksi
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID != 1 || created.Jumlah != 150000 || created.Jenis != "pemasukan" {
		t.Fatalf("unexpected transaksi: %+v", created)
	}

	rec = doJSON(t, h, http.MethodGet, "/api/transaksi", "")
	var list []Transaksi
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Keterangan != "Penjualan harian" {
		t.Fatalf("unexpected list: %+v", list)
	}
}

func TestTransaksiListEmptyIsArray(t *testing.T) {
	rec := doJSON(t, newMux(newMemStore()), http.MethodGet, "/api/transaksi", "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("expected [], got %s", rec.Body.String())
	}
}

func TestTransaksiValidation(t *testing.T) {
	s := newMemStore()
	h := newMux(s)
	cases := map[string]string{
		"bukan json":           `nope`,
		"field asing":          `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":1,"foo":1}`,
		"tanggal salah":        `{"tanggal":"01-12-2026","jenis":"pemasukan","keterangan":"x","jumlah":1}`,
		"jenis salah":          `{"tanggal":"2026-12-01","jenis":"lain","keterangan":"x","jumlah":1}`,
		"keterangan kosong":    `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"  ","jumlah":1}`,
		"jumlah nol":           `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":0}`,
		"jumlah negatif":       `{"tanggal":"2026-12-01","jenis":"pengeluaran","keterangan":"x","jumlah":-5}`,
		"jumlah di atas batas": `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":100000000001}`,
		"data sisa":            validBody + `{"x":1}`,
	}
	for name, body := range cases {
		rec := doJSON(t, h, http.MethodPost, "/api/transaksi", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rec.Code)
		}
	}
	if n := len(s.list()); n != 0 {
		t.Fatalf("input tidak valid tersimpan: %d transaksi", n)
	}
}

func TestTransaksiJumlahMaksimum(t *testing.T) {
	h := newMux(newMemStore())
	body := `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":100000000000}`
	if rec := doJSON(t, h, http.MethodPost, "/api/transaksi", body); rec.Code != http.StatusCreated {
		t.Fatalf("jumlah tepat di batas harus diterima, got %d", rec.Code)
	}
}

func TestTotalMaksimumTepatDiJS(t *testing.T) {
	const maxSafeInteger = 1<<53 - 1
	if total := int64(maxJumlah) * maxTransaksi; total > maxSafeInteger {
		t.Fatalf("maxJumlah*maxTransaksi = %d melewati 2^53", total)
	}
}

func TestSaveGagalTidakMeninggalkanFileTmp(t *testing.T) {
	dir := t.TempDir()
	// Tujuan rename berupa direktori, sehingga rename gagal setelah file tmp ditulis.
	path := filepath.Join(dir, "transaksi.json")
	if err := os.MkdirAll(filepath.Join(path, "isi"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := newMemStore()
	if err := s.save(path); err == nil {
		t.Fatal("save ke tujuan berupa direktori harus gagal")
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("file .tmp tertinggal: %v", err)
	}
}

func TestTransaksiContentType(t *testing.T) {
	s := newMemStore()
	h := newMux(s)
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded", "text/plain;charset=UTF-8"} {
		rec := doType(t, h, http.MethodPost, "/api/transaksi", validBody, ct)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: expected 415, got %d", ct, rec.Code)
		}
	}
	rec := doType(t, h, http.MethodPost, "/api/transaksi", validBody, "application/json; charset=utf-8")
	if rec.Code != http.StatusCreated {
		t.Fatalf("application/json dengan charset harus diterima, got %d", rec.Code)
	}
	if n := len(s.list()); n != 1 {
		t.Fatalf("expected 1 transaksi, got %d", n)
	}
}

func TestTransaksiBatasJumlahRecord(t *testing.T) {
	s := newMemStore()
	s.items = make([]Transaksi, maxTransaksi)
	rec := doJSON(t, newMux(s), http.MethodPost, "/api/transaksi", validBody)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rec.Code)
	}
	if len(s.items) != maxTransaksi {
		t.Fatalf("jumlah record berubah: %d", len(s.items))
	}
}

func TestTransaksiDelete(t *testing.T) {
	h := newMux(newMemStore())
	doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)

	if rec := doJSON(t, h, http.MethodDelete, "/api/transaksi/1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/api/transaksi/1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/api/transaksi/abc", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestTransaksiPersistence(t *testing.T) {
	dir := t.TempDir()
	h := newMux(mustStore(t, dir))
	doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)

	s2 := mustStore(t, dir)
	list := s2.list()
	if len(list) != 1 || list[0].Jumlah != 150000 {
		t.Fatalf("data tidak bertahan: %+v", list)
	}
	rec := doJSON(t, newMux(s2), http.MethodPost, "/api/transaksi", validBody)
	var created Transaksi
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID != 2 {
		t.Fatalf("expected id 2, got %d", created.ID)
	}
}

func TestTransaksiGagalSimpanDibalas500(t *testing.T) {
	dir := t.TempDir()
	s := mustStore(t, dir)
	h := newMux(s)
	if rec := doJSON(t, h, http.MethodPost, "/api/transaksi", validBody); rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	// Arahkan penyimpanan ke direktori yang tidak ada agar penulisan gagal.
	s.path = filepath.Join(dir, "tidak-ada", "transaksi.json")

	rec := doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST: expected 500, got %d", rec.Code)
	}
	if n := len(s.list()); n != 1 {
		t.Fatalf("POST gagal harus dibatalkan di memori, ada %d transaksi", n)
	}

	rec = doJSON(t, h, http.MethodDelete, "/api/transaksi/1", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE: expected 500, got %d", rec.Code)
	}
	if n := len(s.list()); n != 1 {
		t.Fatalf("DELETE gagal harus dibatalkan di memori, ada %d transaksi", n)
	}

	// ID tidak terpakai oleh POST yang gagal.
	s.path = filepath.Join(dir, "transaksi.json")
	rec = doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)
	var created Transaksi
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if rec.Code != http.StatusCreated || created.ID != 2 {
		t.Fatalf("expected 201 id 2, got %d id %d", rec.Code, created.ID)
	}
}

func TestStoreFileRusakGagal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transaksi.json")
	if err := os.WriteFile(path, []byte("{rusak"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newStore(dir); err == nil {
		t.Fatal("file data rusak harus menghasilkan error")
	}
	if b, _ := os.ReadFile(path); string(b) != "{rusak" {
		t.Fatalf("file rusak tidak boleh ditimpa: %s", b)
	}
}

func TestStoreFileNullMenjadiDaftarKosong(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "transaksi.json"), []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := doJSON(t, newMux(mustStore(t, dir)), http.MethodGet, "/api/transaksi", "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("expected [], got %s", rec.Body.String())
	}
}

func TestStoreIzinFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := mustStore(t, dir)
	doJSON(t, newMux(s), http.MethodPost, "/api/transaksi", validBody)

	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("izin direktori %v, want 0700", di.Mode().Perm())
	}
	fi, err := os.Stat(filepath.Join(dir, "transaksi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("izin file %v, want 0600", fi.Mode().Perm())
	}
}

func TestTransaksiPage(t *testing.T) {
	rec := doJSON(t, newMux(newMemStore()), http.MethodGet, "/transaksi.html", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pencatatan Transaksi") {
		t.Fatalf("halaman transaksi tidak dilayani: %d", rec.Code)
	}
}

func TestIndex(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	newMux(newMemStore()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Website Pembukuan") {
		t.Fatalf("expected title in body, got %s", rec.Body.String())
	}
}
