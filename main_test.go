package main

import (
	"encoding/json"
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
