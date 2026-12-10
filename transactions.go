package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	jenisPemasukan   = "pemasukan"
	jenisPengeluaran = "pengeluaran"
)

type Transaction struct {
	ID         int    `json:"id"`
	Tanggal    string `json:"tanggal"`
	Keterangan string `json:"keterangan"`
	Jenis      string `json:"jenis"`
	Jumlah     int64  `json:"jumlah"`
}

// store menyimpan transaksi di memori dan, bila path tersedia, di file JSON.
type store struct {
	mu   sync.Mutex
	path string
	list []Transaction
}

func dataDir() string {
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		return dir
	}
	return "data"
}

// newStore memuat data dari dir; bila dir tidak bisa ditulis, dicoba
// /tmp/pembukuan-data, dan bila gagal juga data hanya disimpan di memori.
func newStore(dir string) *store {
	s := &store{}
	for _, d := range []string{dir, filepath.Join(os.TempDir(), "pembukuan-data")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			continue
		}
		path := filepath.Join(d, "transactions.json")
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &s.list)
		} else if !os.IsNotExist(err) {
			continue
		}
		if f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644); err == nil {
			f.Close()
			s.path = path
			break
		}
	}
	return s
}

func (s *store) all() []Transaction {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Transaction(nil), s.list...)
}

func (s *store) add(t Transaction) (Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.list {
		if e.ID > t.ID {
			t.ID = e.ID
		}
	}
	t.ID++
	s.list = append(s.list, t)
	if s.path == "" {
		return t, nil
	}
	data, err := json.MarshalIndent(s.list, "", "  ")
	if err == nil {
		err = os.WriteFile(s.path, data, 0o644)
	}
	return t, err
}

type transactionsResponse struct {
	Transaksi   []Transaction `json:"transaksi"`
	Pemasukan   int64         `json:"total_pemasukan"`
	Pengeluaran int64         `json:"total_pengeluaran"`
	Saldo       int64         `json:"saldo"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// listHandler: GET /api/transactions?jenis=&q= — terbaru lebih dulu.
func (s *store) listHandler(w http.ResponseWriter, r *http.Request) {
	jenis := r.URL.Query().Get("jenis")
	if jenis != "" && jenis != jenisPemasukan && jenis != jenisPengeluaran {
		writeError(w, http.StatusBadRequest, "jenis tidak valid")
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	resp := transactionsResponse{Transaksi: []Transaction{}}
	for _, t := range s.all() {
		if jenis != "" && t.Jenis != jenis {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Keterangan), q) {
			continue
		}
		resp.Transaksi = append(resp.Transaksi, t)
		if t.Jenis == jenisPemasukan {
			resp.Pemasukan += t.Jumlah
		} else {
			resp.Pengeluaran += t.Jumlah
		}
	}
	resp.Saldo = resp.Pemasukan - resp.Pengeluaran
	sort.SliceStable(resp.Transaksi, func(i, j int) bool {
		a, b := resp.Transaksi[i], resp.Transaksi[j]
		if a.Tanggal != b.Tanggal {
			return a.Tanggal > b.Tanggal
		}
		return a.ID > b.ID
	})
	writeJSON(w, http.StatusOK, resp)
}

// createHandler: POST /api/transactions.
func (s *store) createHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	var in Transaction
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return
	}
	in.Keterangan = strings.TrimSpace(in.Keterangan)
	if _, err := time.Parse("2006-01-02", in.Tanggal); err != nil {
		writeError(w, http.StatusBadRequest, "tanggal harus berformat YYYY-MM-DD")
		return
	}
	if in.Keterangan == "" {
		writeError(w, http.StatusBadRequest, "keterangan wajib diisi")
		return
	}
	if in.Jenis != jenisPemasukan && in.Jenis != jenisPengeluaran {
		writeError(w, http.StatusBadRequest, "jenis harus pemasukan atau pengeluaran")
		return
	}
	if in.Jumlah <= 0 {
		writeError(w, http.StatusBadRequest, "jumlah harus lebih dari 0")
		return
	}
	in.ID = 0
	created, err := s.add(in)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "gagal menyimpan transaksi")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
