package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/transactions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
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
		"jumlah besar":  `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":100000000001}`,
		"jumlah int64":  `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":9223372036854775808}`,
		"ket panjang":   `{"tanggal":"2026-01-05","keterangan":"` + strings.Repeat("a", 201) + `","jenis":"pemasukan","jumlah":1}`,
		"field asing":   `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1,"id":9}`,
		"data sisa":     `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1} {}`,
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

func TestCreateRequiresJSONContentType(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))
	body := `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`
	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		req := httptest.NewRequest(http.MethodPost, "/api/transactions", strings.NewReader(body))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("Content-Type %q: expected 415, got %d", ct, rec.Code)
		}
	}
	if resp := list(t, h, ""); len(resp.Transaksi) != 0 {
		t.Fatalf("rejected request must not be stored: %+v", resp)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/transactions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 with charset param, got %d", rec.Code)
	}
}

func TestListPagination(t *testing.T) {
	h := newMuxWithStore(newStore(t.TempDir()))
	for i := 1; i <= 5; i++ {
		post(h, fmt.Sprintf(`{"tanggal":"2026-01-%02d","keterangan":"t%d","jenis":"pemasukan","jumlah":10}`, i, i))
	}
	resp := list(t, h, "?limit=2&offset=1")
	if resp.Total != 5 || len(resp.Transaksi) != 2 || resp.Transaksi[0].Keterangan != "t4" {
		t.Fatalf("unexpected page: %+v", resp)
	}
	if resp.Saldo != 50 {
		t.Fatalf("saldo must cover all filtered rows, got %d", resp.Saldo)
	}
	if resp := list(t, h, "?offset=10"); len(resp.Transaksi) != 0 || resp.Total != 5 {
		t.Fatalf("unexpected page past end: %+v", resp)
	}
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=x", "?offset=-1"} {
		req := httptest.NewRequest(http.MethodGet, "/api/transactions"+q, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", q, rec.Code)
		}
	}
}

func TestStoreFull(t *testing.T) {
	s := newStore(t.TempDir())
	s.list = make([]Transaction, maxTransaksi)
	rec := post(newMuxWithStore(s), `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d", rec.Code)
	}
}

func TestCorruptFileIsNotOverwritten(t *testing.T) {
	cases := map[string]string{
		"json rusak":   `{not json`,
		"jenis salah":  `[{"id":1,"tanggal":"2026-01-05","keterangan":"x","jenis":"lain","jumlah":1}]`,
		"id ganda":     `[{"id":1,"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1},{"id":1,"tanggal":"2026-01-05","keterangan":"y","jenis":"pemasukan","jumlah":1}]`,
		"jumlah besar": `[{"id":1,"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":999999999999999}]`,
	}
	for name, content := range cases {
		dir := t.TempDir()
		path := filepath.Join(dir, "transactions.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		h := newMuxWithStore(newStore(dir))

		if rec := post(h, `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: POST expected 503, got %d", name, rec.Code)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/transactions", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: GET expected 503, got %d", name, rec.Code)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("%s: corrupt file was modified: %s", name, got)
		}
	}
}

func TestEmptyFileIsValid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "transactions.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h := newMuxWithStore(newStore(dir))
	if rec := post(h, `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`); rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}
}

func TestFailedWriteLeavesNoTransaction(t *testing.T) {
	s := newStore(t.TempDir())
	s.path = filepath.Join(t.TempDir(), "hilang", "transactions.json") // direktori tidak ada → tulis gagal
	h := newMuxWithStore(s)
	body := `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`

	for i := 0; i < 2; i++ {
		if rec := post(h, body); rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
	}
	if resp := list(t, h, ""); len(resp.Transaksi) != 0 {
		t.Fatalf("failed write must not leave transactions: %+v", resp)
	}
}

func TestSavedFileIsPrivateAndClean(t *testing.T) {
	dir := t.TempDir()
	h := newMuxWithStore(newStore(dir))
	post(h, `{"tanggal":"2026-01-05","keterangan":"x","jenis":"pemasukan","jumlah":1}`)

	info, err := os.Stat(filepath.Join(dir, "transactions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %v", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected only the data file, got %v", entries)
	}
}
