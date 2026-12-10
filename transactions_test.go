package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testStore() *transactionStore {
	return &transactionStore{items: []Transaction{
		{ID: "1", Date: "2026-01-01", Type: "masuk", Category: "Gaji", Description: "Gaji Januari", Amount: 5000},
		{ID: "2", Date: "2026-01-05", Type: "keluar", Category: "Makan", Description: "Makan siang", Amount: 50},
		{ID: "3", Date: "2026-02-01", Type: "keluar", Category: "Transport", Description: "Bensin", Amount: 100},
		{ID: "4", Date: "2026-02-10", Type: "keluar", Category: "Makan", Description: "Makan malam", Amount: 70},
	}}
}

func doList(t *testing.T, query string) (int, transactionList) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/transactions"+query, nil)
	rec := httptest.NewRecorder()
	newMuxWithStore(testStore()).ServeHTTP(rec, req)
	var out transactionList
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
	}
	return rec.Code, out
}

func TestListDefaultSortedNewestFirst(t *testing.T) {
	code, out := doList(t, "")
	if code != 200 || out.Total != 4 || out.Page != 1 || out.TotalPages != 1 {
		t.Fatalf("unexpected: %d %+v", code, out)
	}
	if out.Data[0].ID != "4" || out.Data[3].ID != "1" {
		t.Fatalf("unexpected order: %+v", out.Data)
	}
}

func TestListFilters(t *testing.T) {
	cases := []struct {
		query string
		total int
	}{
		{"?type=keluar", 3},
		{"?category=makan", 2},
		{"?from=2026-01-05&to=2026-02-01", 2},
		{"?q=MAKAN", 2},
		{"?type=masuk&category=makan", 0},
	}
	for _, c := range cases {
		code, out := doList(t, c.query)
		if code != 200 || out.Total != c.total || len(out.Data) != c.total {
			t.Errorf("%s: code=%d total=%d data=%d, want %d", c.query, code, out.Total, len(out.Data), c.total)
		}
	}
}

func TestListPagination(t *testing.T) {
	code, out := doList(t, "?per_page=3&page=2")
	if code != 200 || len(out.Data) != 1 || out.Total != 4 || out.TotalPages != 2 || out.Data[0].ID != "1" {
		t.Fatalf("unexpected: %d %+v", code, out)
	}
	code, out = doList(t, "?per_page=3&page=9")
	if code != 200 || len(out.Data) != 0 || out.Total != 4 {
		t.Fatalf("unexpected: %d %+v", code, out)
	}
}

func TestListExtremePage(t *testing.T) {
	for _, q := range []string{
		"?page=100000000000000000&per_page=100",
		"?page=9223372036854775807&per_page=100",
		"?page=9223372036854775807",
	} {
		code, out := doList(t, q)
		if code != 200 || len(out.Data) != 0 || out.Total != 4 {
			t.Errorf("%s: unexpected %d %+v", q, code, out)
		}
	}
}

func TestListParamTooLong(t *testing.T) {
	long := strings.Repeat("a", maxParamLen+1)
	for _, q := range []string{"?q=" + long, "?category=" + long} {
		if code, _ := doList(t, q); code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", code)
		}
	}
}

func TestListInvalidParams(t *testing.T) {
	for _, q := range []string{"?page=0", "?page=x", "?per_page=-1", "?type=lain", "?from=kemarin", "?to=2026-13-40"} {
		if code, _ := doList(t, q); code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", q, code)
		}
	}
}

func TestListEmptyReturnsArray(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/transactions", nil)
	rec := httptest.NewRecorder()
	newMuxWithStore(&transactionStore{}).ServeHTTP(rec, req)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["data"]) != "[]" {
		t.Fatalf("expected [], got %s", raw["data"])
	}
}
