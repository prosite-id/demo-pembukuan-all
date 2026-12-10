package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPerPage = 20
	maxPerPage     = 100
	maxParamLen    = 100
)

type Transaction struct {
	ID          string `json:"id"`
	Date        string `json:"date"` // YYYY-MM-DD
	Type        string `json:"type"` // "masuk" atau "keluar"
	Category    string `json:"category"`
	Description string `json:"description"`
	Amount      int64  `json:"amount"`
}

type transactionList struct {
	Data       []Transaction `json:"data"`
	Page       int           `json:"page"`
	PerPage    int           `json:"per_page"`
	Total      int           `json:"total"`
	TotalPages int           `json:"total_pages"`
}

type transactionStore struct {
	items []Transaction
}

// loadTransactions membaca transactions.json dari DATA_DIR bila ada;
// (fallback /tmp/pembukuan-data); bila tidak ada, daftar dimulai kosong.
func loadTransactions() *transactionStore {
	s := &transactionStore{items: []Transaction{}}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/tmp/pembukuan-data"
	}
	b, err := os.ReadFile(filepath.Join(dir, "transactions.json"))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("gagal membaca transactions.json: %v", err)
		}
		return s
	}
	var items []Transaction
	if err := json.Unmarshal(b, &items); err != nil {
		log.Printf("transactions.json tidak valid: %v", err)
		return s
	}
	s.items = items
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parsePositive(raw string, def int) (int, bool) {
	if raw == "" {
		return def, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func (s *transactionStore) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	page, ok := parsePositive(q.Get("page"), 1)
	if !ok {
		writeError(w, http.StatusBadRequest, "page harus bilangan bulat >= 1")
		return
	}
	perPage, ok := parsePositive(q.Get("per_page"), defaultPerPage)
	if !ok {
		writeError(w, http.StatusBadRequest, "per_page harus bilangan bulat >= 1")
		return
	}
	if perPage > maxPerPage {
		perPage = maxPerPage
	}

	typ := q.Get("type")
	if typ != "" && typ != "masuk" && typ != "keluar" {
		writeError(w, http.StatusBadRequest, "type harus 'masuk' atau 'keluar'")
		return
	}
	from, to := q.Get("from"), q.Get("to")
	for _, d := range []string{from, to} {
		if d == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", d); err != nil {
			writeError(w, http.StatusBadRequest, "from/to harus berformat YYYY-MM-DD")
			return
		}
	}
	if len(q.Get("category")) > maxParamLen || len(q.Get("q")) > maxParamLen {
		writeError(w, http.StatusBadRequest, "category/q terlalu panjang")
		return
	}
	category := strings.ToLower(q.Get("category"))
	search := strings.ToLower(q.Get("q"))

	filtered := []Transaction{}
	for _, t := range s.items {
		if typ != "" && t.Type != typ {
			continue
		}
		if category != "" && strings.ToLower(t.Category) != category {
			continue
		}
		if from != "" && t.Date < from {
			continue
		}
		if to != "" && t.Date > to {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(t.Description), search) {
			continue
		}
		filtered = append(filtered, t)
	}

	// Terbaru dulu; ID sebagai pembeda agar urutan stabil.
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Date != filtered[j].Date {
			return filtered[i].Date > filtered[j].Date
		}
		return filtered[i].ID > filtered[j].ID
	})

	total := len(filtered)
	totalPages := (total + perPage - 1) / perPage
	// Bandingkan page dengan totalPages sebelum mengalikan agar tidak overflow.
	start, end := total, total
	if page <= totalPages {
		start = (page - 1) * perPage
		end = start + perPage
		if end > total {
			end = total
		}
	}

	writeJSON(w, http.StatusOK, transactionList{
		Data:       filtered[start:end],
		Page:       page,
		PerPage:    perPage,
		Total:      total,
		TotalPages: totalPages,
	})
}
