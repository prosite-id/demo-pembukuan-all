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

func TestRingkasan(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	data := `[{"jenis":"pemasukan","jumlah":1000},{"jenis":"pengeluaran","jumlah":400}]`
	if err := os.WriteFile(filepath.Join(dir, "transaksi.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/ringkasan", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	var got ringkasan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := ringkasan{Pemasukan: 1000, Pengeluaran: 400, Saldo: 600, JumlahTransaksi: 2}
	if rec.Code != http.StatusOK || got != want {
		t.Fatalf("got %d %+v, want %+v", rec.Code, got, want)
	}
}

func TestRingkasanKosong(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	got, err := hitungRingkasan()
	if err != nil || got != (ringkasan{}) {
		t.Fatalf("expected zero, got %+v, %v", got, err)
	}
}

func TestRingkasanJenisTakDikenalDilewati(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	data := `[{"jenis":"lain","jumlah":999},{"jenis":"pemasukan","jumlah":50}]`
	if err := os.WriteFile(filepath.Join(dir, "transaksi.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := hitungRingkasan()
	want := ringkasan{Pemasukan: 50, Saldo: 50, JumlahTransaksi: 1}
	if err != nil || got != want {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestRingkasanDataTidakValid(t *testing.T) {
	kasus := map[string]string{
		"json rusak": `[{"jenis":`,
		"negatif":    `[{"jenis":"pemasukan","jumlah":-5}]`,
		"luapan":     `[{"jenis":"pemasukan","jumlah":9223372036854775807},{"jenis":"pemasukan","jumlah":1}]`,
	}
	for nama, data := range kasus {
		t.Run(nama, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("DATA_DIR", dir)
			if err := os.WriteFile(filepath.Join(dir, "transaksi.json"), []byte(data), 0o644); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			newMux().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ringkasan", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("expected 500, got %d", rec.Code)
			}
		})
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
