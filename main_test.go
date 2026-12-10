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
	newMux(newStore("")).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func doJSON(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const validBody = `{"tanggal":"2026-12-01","jenis":"pemasukan","kategori":"Penjualan","keterangan":"Penjualan harian","jumlah":150000}`

func TestTransaksiCreateAndList(t *testing.T) {
	h := newMux(newStore(""))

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
	rec := doJSON(t, newMux(newStore("")), http.MethodGet, "/api/transaksi", "")
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("expected [], got %s", rec.Body.String())
	}
}

func TestTransaksiValidation(t *testing.T) {
	h := newMux(newStore(""))
	cases := map[string]string{
		"bukan json":        `nope`,
		"field asing":       `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":1,"foo":1}`,
		"tanggal salah":     `{"tanggal":"01-12-2026","jenis":"pemasukan","keterangan":"x","jumlah":1}`,
		"jenis salah":       `{"tanggal":"2026-12-01","jenis":"lain","keterangan":"x","jumlah":1}`,
		"keterangan kosong": `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"  ","jumlah":1}`,
		"jumlah nol":        `{"tanggal":"2026-12-01","jenis":"pemasukan","keterangan":"x","jumlah":0}`,
		"jumlah negatif":    `{"tanggal":"2026-12-01","jenis":"pengeluaran","keterangan":"x","jumlah":-5}`,
	}
	for name, body := range cases {
		rec := doJSON(t, h, http.MethodPost, "/api/transaksi", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", name, rec.Code)
		}
	}
	if n := len(newStore("").list()); n != 0 {
		t.Fatalf("expected empty store, got %d", n)
	}
}

func TestTransaksiDelete(t *testing.T) {
	h := newMux(newStore(""))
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
	h := newMux(newStore(dir))
	doJSON(t, h, http.MethodPost, "/api/transaksi", validBody)

	s2 := newStore(dir)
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

func TestTransaksiPage(t *testing.T) {
	rec := doJSON(t, newMux(newStore("")), http.MethodGet, "/transaksi.html", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pencatatan Transaksi") {
		t.Fatalf("halaman transaksi tidak dilayani: %d", rec.Code)
	}
}

func TestIndex(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	newMux(newStore("")).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Website Pembukuan") {
		t.Fatalf("expected title in body, got %s", rec.Body.String())
	}
}
