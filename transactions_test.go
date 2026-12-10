package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/transactions", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func list(t *testing.T, h http.Handler, query string) transactionsResponse {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/transactions"+query, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp transactionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestListEmpty(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))
	resp := list(t, h, "")
	if resp.Transaksi == nil || len(resp.Transaksi) != 0 || resp.Saldo != 0 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestCreateAndList(t *testing.T) {
	dir := t.TempDir()
	h := newMuxWithStore(newStore(dir))

	bodies := []string{
		`{"tanggal":"2026-01-05","keterangan":"Penjualan Jasa","jenis":"pemasukan","jumlah":1000000}`,
		`{"tanggal":"2026-01-10","keterangan":"Beli ATK","jenis":"pengeluaran","jumlah":250000}`,
		`{"tanggal":"2026-01-07","keterangan":"Penjualan Barang","jenis":"pemasukan","jumlah":500000}`,
	}
	for _, b := range bodies {
		if rec := post(h, b); rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
		}
	}

	resp := list(t, h, "")
	if len(resp.Transaksi) != 3 {
		t.Fatalf("expected 3 transactions, got %d", len(resp.Transaksi))
	}
	if resp.Transaksi[0].Tanggal != "2026-01-10" || resp.Transaksi[2].Tanggal != "2026-01-05" {
		t.Fatalf("expected newest first, got %+v", resp.Transaksi)
	}
	if resp.Pemasukan != 1500000 || resp.Pengeluaran != 250000 || resp.Saldo != 1250000 {
		t.Fatalf("unexpected totals: %+v", resp)
	}

	// data persisten: store baru dari direktori yang sama membaca ulang file.
	reloaded := list(t, newMuxWithStore(newStore(dir)), "")
	if len(reloaded.Transaksi) != 3 {
		t.Fatalf("expected 3 persisted transactions, got %d", len(reloaded.Transaksi))
	}
}

func TestListFilter(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))
	post(h, `{"tanggal":"2026-01-05","keterangan":"Penjualan Jasa","jenis":"pemasukan","jumlah":100}`)
	post(h, `{"tanggal":"2026-01-06","keterangan":"Beli ATK","jenis":"pengeluaran","jumlah":40}`)

	if resp := list(t, h, "?jenis=pengeluaran"); len(resp.Transaksi) != 1 || resp.Saldo != -40 {
		t.Fatalf("unexpected jenis filter: %+v", resp)
	}
	if resp := list(t, h, "?q=jasa"); len(resp.Transaksi) != 1 || resp.Transaksi[0].Keterangan != "Penjualan Jasa" {
		t.Fatalf("unexpected q filter: %+v", resp)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/transactions?jenis=lain", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestCreateValidation(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))
	cases := map[string]string{
		"bukan json":    `{`,
		"tanggal salah": `{"tanggal":"05-01-2026","keterangan":"x","jenis":"pemasukan","jumlah":1}`,
		"tanpa ket":     `{"tanggal":"2026-01-05","keterangan":"  ","jenis":"pemasukan","jumlah":1}`,
		"jenis salah":   `{"tanggal":"2026-01-05","keterangan":"x","jenis":"lain","jumlah":1}`,
		"jumlah nol":    `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":0}`,
	}
	for name, body := range cases {
		if rec := post(h, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rec.Code)
		}
	}
	if resp := list(t, h, ""); len(resp.Transaksi) != 0 {
		t.Fatalf("invalid input must not be stored: %+v", resp)
	}
}
