package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func doReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const validBody = `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"Penjualan","keterangan":"Order #1","jumlah":150000}`

func TestTransaksiCRUD(t *testing.T) {
	h := newMuxWithStore(newTransaksiStore(""))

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
	h := newMuxWithStore(newTransaksiStore(""))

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
	h := newMuxWithStore(newTransaksiStore(""))
	cases := map[string]string{
		"json rusak":      `{`,
		"field asing":     `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":1,"x":1}`,
		"tanggal salah":   `{"tanggal":"01-12-2026","tipe":"pemasukan","kategori":"A","jumlah":1}`,
		"tipe salah":      `{"tanggal":"2026-12-01","tipe":"lain","kategori":"A","jumlah":1}`,
		"kategori kosong": `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"  ","jumlah":1}`,
		"jumlah nol":      `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":0}`,
		"jumlah negatif":  `{"tanggal":"2026-12-01","tipe":"pemasukan","kategori":"A","jumlah":-5}`,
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

func TestTransaksiPersistence(t *testing.T) {
	dir := t.TempDir()
	s1 := newTransaksiStore(dir)
	if _, err := s1.create(transaksiInput{Tanggal: "2026-12-01", Tipe: tipePemasukan, Kategori: "A", Jumlah: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := s1.create(transaksiInput{Tanggal: "2026-12-01", Tipe: tipePemasukan, Kategori: "B", Jumlah: 20}); err != nil {
		t.Fatal(err)
	}

	s2 := newTransaksiStore(dir)
	if got := s2.list(""); len(got) != 2 {
		t.Fatalf("expected 2 items after reload, got %d", len(got))
	}
	tr, err := s2.create(transaksiInput{Tanggal: "2026-12-01", Tipe: tipePemasukan, Kategori: "C", Jumlah: 30})
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != 3 {
		t.Fatalf("expected next id 3, got %d", tr.ID)
	}
}
