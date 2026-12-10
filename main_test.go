package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestTambahValidasiBatas(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	mux := newMux()
	post := func(body string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/transaksi", strings.NewReader(body)))
		return rec.Code
	}
	pre := `{"tanggal":"2026-01-05","jenis":"pemasukan",`
	cases := map[string]string{
		"jumlah nol":           pre + `"jumlah":0}`,
		"jumlah negatif":       pre + `"jumlah":-5}`,
		"jumlah terlalu besar": pre + `"jumlah":9000000000000000000}`,
		"keterangan panjang":   pre + `"jumlah":1,"keterangan":"` + strings.Repeat("x", maxKeterangan+1) + `"}`,
		"body melebihi batas":  pre + `"jumlah":1,"keterangan":"` + strings.Repeat("x", maxBodyBytes) + `"}`,
	}
	for name, body := range cases {
		if c := post(body); c != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, c)
		}
	}
}

func TestLaporanDariSetelahSampai(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/laporan?dari=2026-03-01&sampai=2026-02-01", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestStoreBatasJumlahTransaksi(t *testing.T) {
	s := &store{data: make([]Transaksi, maxTransaksi)}
	if _, err := s.add(Transaksi{Tanggal: "2026-01-01", Jenis: jenisPemasukan, Jumlah: 1}); err != errPenuh {
		t.Fatalf("expected errPenuh, got %v", err)
	}
}

func TestStoreFileKorupTidakDitimpa(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	path := dir + "/transaksi.json"
	if err := os.WriteFile(path, []byte(`[{"id":1`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newStore()
	if _, err := s.add(Transaksi{Tanggal: "2026-01-01", Jenis: jenisPemasukan, Jumlah: 1}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != `[{"id":1` {
		t.Fatalf("file korup tidak boleh ditimpa, got %s", b)
	}
}

func TestStoreDataFileTidakValid(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	raw := `[{"id":1,"tanggal":"2026-01-01","jenis":"lain","jumlah":5}]`
	if err := os.WriteFile(dir+"/transaksi.json", []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := newStore(); len(s.data) != 0 || s.path != "" {
		t.Fatalf("data tidak valid harus ditolak: %+v", s)
	}
}

func TestStorePersistAtomikDanIzin(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	s := newStore()
	if _, err := s.add(Transaksi{Tanggal: "2026-01-01", Jenis: jenisPemasukan, Jumlah: 1}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dir + "/transaksi.json")
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("izin file harus 0600: %v %v", fi, err)
	}
	if _, err := os.Stat(dir + "/transaksi.json.tmp"); !os.IsNotExist(err) {
		t.Fatalf("file sementara harus sudah di-rename")
	}
	if got := len(newStore().data); got != 1 {
		t.Fatalf("expected 1 transaksi dimuat ulang, got %d", got)
	}
}

func TestStoreGagalSimpanMengembalikanError(t *testing.T) {
	s := &store{path: t.TempDir() + "/tidak-ada/transaksi.json"}
	if _, err := s.add(Transaksi{Tanggal: "2026-01-01", Jenis: jenisPemasukan, Jumlah: 1}); err != errSimpan {
		t.Fatalf("expected errSimpan, got %v", err)
	}
	if len(s.data) != 0 {
		t.Fatalf("data harus di-rollback")
	}
}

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

func TestLaporan(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	mux := newMux()

	post := func(body string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/transaksi", strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := post(`{"tanggal":"2026-01-05","jenis":"pemasukan","jumlah":1000}`); c != http.StatusCreated {
		t.Fatalf("expected 201, got %d", c)
	}
	if c := post(`{"tanggal":"2026-02-05","jenis":"pengeluaran","jumlah":300}`); c != http.StatusCreated {
		t.Fatalf("expected 201, got %d", c)
	}
	if c := post(`{"tanggal":"bukan","jenis":"pemasukan","jumlah":1}`); c != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", c)
	}
	if c := post(`{"tanggal":"2026-01-05","jenis":"lain","jumlah":1}`); c != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", c)
	}

	get := func(url string) (int, Laporan) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		var l Laporan
		_ = json.Unmarshal(rec.Body.Bytes(), &l)
		return rec.Code, l
	}
	code, l := get("/api/laporan")
	if code != 200 || l.JumlahTransaksi != 2 || l.TotalPemasukan != 1000 || l.TotalPengeluaran != 300 || l.Saldo != 700 {
		t.Fatalf("unexpected laporan: %d %+v", code, l)
	}
	code, l = get("/api/laporan?dari=2026-02-01&sampai=2026-02-28")
	if code != 200 || l.JumlahTransaksi != 1 || l.Saldo != -300 {
		t.Fatalf("unexpected laporan filter: %d %+v", code, l)
	}
	if code, _ = get("/api/laporan?dari=xx"); code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", code)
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
