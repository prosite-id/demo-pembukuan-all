package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const testToken = "rahasia-uji"

func newTestStore(t *testing.T, dir string) *transaksiStore {
	t.Helper()
	s, err := newTransaksiStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	return newMuxWithStore(newTestStore(t, ""), testToken)
}

// doReq mengirim request dengan token yang valid.
func doReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doReqAuth(t, h, method, path, body, "Bearer "+testToken)
}

func doReqAuth(t *testing.T, h http.Handler, method, path, body, auth string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const validBody = `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"Penjualan","keterangan":"Order #1","jumlah":150000}`

func validInput(kategori string) transaksiInput {
	return transaksiInput{Tanggal: "2026-12-01", Tipe: tipePemasukan, Kategori: kategori, Jumlah: 10}
}

func TestTransaksiCRUD(t *testing.T) {
	h := newTestHandler(t)

	rec := doReq(t, h, http.MethodPost, "/api/transaksi", validBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created Transaksi
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID != 1 || created.Jumlah != 150000 || created.Kategori != "Penjualan" {
		t.Fatalf("unexpected created: %+v", created)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/transaksi/1" {
		t.Fatalf("unexpected Location: %q", loc)
	}

	rec = doReq(t, h, http.MethodGet, "/api/transaksi/1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get: expected 200, got %d", rec.Code)
	}

	upd := `{"tanggal":"2026-12-02","tipe":"pengeluaran","kategori":"Operasional","keterangan":"Listrik","jumlah":50000}`
	rec = doReq(t, h, http.MethodPut, "/api/transaksi/1", upd)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated Transaksi
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.ID != 1 || updated.Tipe != tipePengeluaran || updated.Jumlah != 50000 {
		t.Fatalf("unexpected updated: %+v", updated)
	}

	rec = doReq(t, h, http.MethodDelete, "/api/transaksi/1", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: expected 204, got %d", rec.Code)
	}
	rec = doReq(t, h, http.MethodGet, "/api/transaksi/1", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get after delete: expected 404, got %d", rec.Code)
	}
	rec = doReq(t, h, http.MethodDelete, "/api/transaksi/1", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete: expected 404, got %d", rec.Code)
	}
}

func TestTransaksiList(t *testing.T) {
	h := newTestHandler(t)

	rec := doReq(t, h, http.MethodGet, "/api/transaksi", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty list: got %d %q", rec.Code, rec.Body.String())
	}

	doReq(t, h, http.MethodPost, "/api/transaksi", validBody)
	doReq(t, h, http.MethodPost, "/api/transaksi",
		`{"tanggal":"2026-12-03","tipe":"pengeluaran","kategori":"Gaji","jumlah":1000}`)

	var all, keluar []Transaksi
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/api/transaksi", "").Body.Bytes(), &all)
	if len(all) != 2 {
		t.Fatalf("expected 2 items, got %d", len(all))
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodGet, "/api/transaksi?tipe=pengeluaran", "").Body.Bytes(), &keluar)
	if len(keluar) != 1 || keluar[0].Kategori != "Gaji" {
		t.Fatalf("unexpected filtered list: %+v", keluar)
	}
	if rec := doReq(t, h, http.MethodGet, "/api/transaksi?tipe=lain", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid filter: expected 400, got %d", rec.Code)
	}
}

func TestTransaksiValidation(t *testing.T) {
	h := newTestHandler(t)
	cases := map[string]string{
		"json rusak":         `{`,
		"field asing":        `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":1,"x":1}`,
		"tanggal salah":      `{"tanggal":"01-12-2026","tipe":"pemasukan","kategori":"A","jumlah":1}`,
		"tipe salah":         `{"tanggal":"2026-12-01","tipe":"lain","kategori":"A","jumlah":1}`,
		"kategori kosong":    `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"  ","jumlah":1}`,
		"kategori panjang":   `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"` + strings.Repeat("k", maxKategori+1) + `","jumlah":1}`,
		"keterangan panjang": `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","keterangan":"` + strings.Repeat("é", maxKeterangan+1) + `","jumlah":1}`,
		"jumlah nol":         `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":0}`,
		"jumlah negatif":     `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":-5}`,
		"jumlah terlalu besar": `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":` +
			strconv.FormatInt(maxJumlah+1, 10) + `}`,
		"data setelah objek": validBody + `xyz`,
		"dua objek":          validBody + validBody,
	}
	for name, body := range cases {
		if rec := doReq(t, h, http.MethodPost, "/api/transaksi", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rec.Code)
		}
	}
	if rec := doReq(t, h, http.MethodGet, "/api/transaksi/abc", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("id non-numerik: expected 400, got %d", rec.Code)
	}
	if rec := doReq(t, h, http.MethodPut, "/api/transaksi/99", validBody); rec.Code != http.StatusNotFound {
		t.Errorf("update tidak ada: expected 404, got %d", rec.Code)
	}
}

func TestTransaksiBatasMaksimumDiterima(t *testing.T) {
	h := newTestHandler(t)
	body := `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"` + strings.Repeat("k", maxKategori) +
		`","keterangan":"` + strings.Repeat("é", maxKeterangan) + `","jumlah":` + strconv.FormatInt(maxJumlah, 10) + `}`
	if rec := doReq(t, h, http.MethodPost, "/api/transaksi", body); rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 pada batas maksimum, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestTransaksiBodyTerlaluBesar(t *testing.T) {
	h := newTestHandler(t)
	body := `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","keterangan":"` +
		strings.Repeat("x", maxBodyBytes) + `","jumlah":1}`
	if rec := doReq(t, h, http.MethodPost, "/api/transaksi", body); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d", rec.Code)
	}
}

func TestTransaksiBatasJumlahData(t *testing.T) {
	s := newTestStore(t, "")
	h := newMuxWithStore(s, testToken)
	for i := 0; i < maxTransaksi; i++ {
		if _, err := s.create(validInput("A")); err != nil {
			t.Fatalf("create #%d: %v", i, err)
		}
	}
	if _, err := s.create(validInput("A")); !errors.Is(err, errBatasTransaksi) {
		t.Fatalf("expected errBatasTransaksi, got %v", err)
	}
	if rec := doReq(t, h, http.MethodPost, "/api/transaksi", validBody); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rec.Code)
	}
	// menghapus satu transaksi membuka kembali ruang
	if rec := doReq(t, h, http.MethodDelete, "/api/transaksi/1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: expected 204, got %d", rec.Code)
	}
	if rec := doReq(t, h, http.MethodPost, "/api/transaksi", validBody); rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 setelah hapus, got %d", rec.Code)
	}
}

func TestTransaksiAutentikasi(t *testing.T) {
	h := newTestHandler(t)
	endpoints := []struct{ method, path string }{
		{http.MethodGet, "/api/transaksi"},
		{http.MethodPost, "/api/transaksi"},
		{http.MethodGet, "/api/transaksi/1"},
		{http.MethodPut, "/api/transaksi/1"},
		{http.MethodDelete, "/api/transaksi/1"},
	}
	for _, e := range endpoints {
		for name, auth := range map[string]string{
			"tanpa header": "",
			"token salah":  "Bearer salah",
			"bukan bearer": "Basic " + testToken,
			"tanpa skema":  testToken,
		} {
			rec := doReqAuth(t, h, e.method, e.path, validBody, auth)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (%s): expected 401, got %d", e.method, e.path, name, rec.Code)
			}
			if rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s %s (%s): WWW-Authenticate tidak ada", e.method, e.path, name)
			}
		}
	}
	// request tanpa token tidak boleh mengubah data
	if got := doReq(t, h, http.MethodGet, "/api/transaksi", "").Body.String(); strings.TrimSpace(got) != "[]" {
		t.Fatalf("data berubah oleh request tanpa token: %s", got)
	}
}

func TestTransaksiTokenBelumDikonfigurasi(t *testing.T) {
	h := newMuxWithStore(newTestStore(t, ""), "")
	// token kosong pada request pun tidak boleh lolos
	for _, auth := range []string{"", "Bearer ", "Bearer apa-saja"} {
		if rec := doReqAuth(t, h, http.MethodGet, "/api/transaksi", "", auth); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("auth %q: expected 503, got %d", auth, rec.Code)
		}
	}
	// /health tetap terbuka
	if rec := doReqAuth(t, h, http.MethodGet, "/health", "", ""); rec.Code != http.StatusOK {
		t.Errorf("/health: expected 200, got %d", rec.Code)
	}
}

func TestTransaksiPersistence(t *testing.T) {
	dir := t.TempDir()
	s1 := newTestStore(t, dir)
	for _, k := range []string{"A", "B"} {
		if _, err := s1.create(validInput(k)); err != nil {
			t.Fatal(err)
		}
	}

	s2 := newTestStore(t, dir)
	if got := s2.list(""); len(got) != 2 {
		t.Fatalf("expected 2 items after reload, got %d", len(got))
	}
	tr, err := s2.create(validInput("C"))
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != 3 {
		t.Fatalf("expected next id 3, got %d", tr.ID)
	}
}

func TestStoreIzinBerkas(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestStore(t, dir)
	if _, err := s.create(validInput("A")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "transaksi.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("berkas data: expected 0600, got %v", fi.Mode().Perm())
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm()&0o077 != 0 {
		t.Errorf("folder data terlalu longgar: %v", di.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, "transaksi.json.tmp")); !os.IsNotExist(err) {
		t.Errorf("berkas .tmp seharusnya tidak tersisa: %v", err)
	}
}

func TestStoreBerkasRusakMenghentikanStart(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "transaksi.json")
	rusak := []byte(`[{"id":1,`)
	if err := os.WriteFile(p, rusak, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := newTransaksiStore(dir)
	if err == nil || s != nil {
		t.Fatalf("expected error untuk berkas rusak, got store=%v err=%v", s, err)
	}
	if !errors.Is(err, errBerkasData) || !strings.Contains(err.Error(), p) {
		t.Errorf("error harus menyebut path dan errBerkasData: %v", err)
	}
	// tidak boleh pindah diam-diam ke folder sementara, dan berkas asli utuh
	entries, _ := os.ReadDir(tmp)
	if len(entries) != 0 {
		t.Errorf("folder sementara seharusnya tidak dibuat: %v", entries)
	}
	if b, _ := os.ReadFile(p); string(b) != string(rusak) {
		t.Errorf("berkas rusak tidak boleh ditimpa: %q", b)
	}
}

func TestStoreBerkasTakTerbacaMenghentikanStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root mengabaikan izin berkas")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	dir := t.TempDir()
	p := filepath.Join(dir, "transaksi.json")
	if err := os.WriteFile(p, []byte(`[]`), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := newTransaksiStore(dir); !errors.Is(err, errBerkasData) {
		t.Fatalf("expected errBerkasData, got %v", err)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("folder sementara seharusnya tidak dibuat: %v", entries)
	}
}

func TestStoreFolderTakBisaDitulisPindahKeTmpPribadi(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	// folder data berada di bawah sebuah berkas, jadi MkdirAll gagal
	blocker := filepath.Join(t.TempDir(), "berkas")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newTestStore(t, filepath.Join(blocker, "data"))
	want := filepath.Join(tmp, tmpFallbackName+"-"+strconv.Itoa(os.Getuid()))
	if s.path != filepath.Join(want, "transaksi.json") {
		t.Fatalf("expected fallback di %s, got %q", want, s.path)
	}
	di, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Errorf("folder fallback: expected 0700, got %v", di.Mode().Perm())
	}
}

func TestStoreFallbackTmpLonggarDitolak(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	shared := filepath.Join(tmp, tmpFallbackName+"-"+strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o755); err != nil { // lepas dari umask
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "berkas")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newTestStore(t, filepath.Join(blocker, "data"))
	if s.path != "" {
		t.Fatalf("folder fallback longgar harus ditolak (memori saja), got %q", s.path)
	}
	if _, err := os.Stat(filepath.Join(shared, "transaksi.json")); !os.IsNotExist(err) {
		t.Errorf("tidak boleh menulis ke folder bersama: %v", err)
	}
}

func TestStoreGagalTulisMembatalkanPerubahan(t *testing.T) {
	dir := t.TempDir()
	s := newTestStore(t, dir)
	if _, err := s.create(validInput("A")); err != nil {
		t.Fatal(err)
	}
	// target rename dijadikan folder agar penulisan gagal
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.create(validInput("B")); err == nil {
		t.Fatal("expected error saat penulisan gagal")
	}
	if got := s.list(""); len(got) != 1 {
		t.Fatalf("perubahan harus dibatalkan, got %d item", len(got))
	}
	if _, err := os.Stat(s.path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("berkas .tmp harus dibersihkan: %v", err)
	}
}
