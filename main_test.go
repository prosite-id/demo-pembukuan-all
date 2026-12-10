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
	if got := hitungRingkasan(); got != (ringkasan{}) {
		t.Fatalf("expected zero, got %+v", got)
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
