package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	jenisPemasukan   = "pemasukan"
	jenisPengeluaran = "pengeluaran"
	layoutTanggal    = "2006-01-02"
)

type Transaksi struct {
	ID         int    `json:"id"`
	Tanggal    string `json:"tanggal"`
	Jenis      string `json:"jenis"`
	Jumlah     int64  `json:"jumlah"`
	Keterangan string `json:"keterangan"`
}

type Laporan struct {
	Dari             string `json:"dari,omitempty"`
	Sampai           string `json:"sampai,omitempty"`
	JumlahTransaksi  int    `json:"jumlah_transaksi"`
	TotalPemasukan   int64  `json:"total_pemasukan"`
	TotalPengeluaran int64  `json:"total_pengeluaran"`
	Saldo            int64  `json:"saldo"`
}

// store menyimpan transaksi di memori dan, bila memungkinkan, di file JSON.
type store struct {
	mu   sync.Mutex
	path string
	data []Transaksi
}

func newStore() *store {
	s := &store{}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/tmp/pembukuan-data"
	}
	if err := os.MkdirAll(dir, 0o755); err == nil {
		s.path = filepath.Join(dir, "transaksi.json")
		if b, err := os.ReadFile(s.path); err == nil {
			_ = json.Unmarshal(b, &s.data)
		}
	}
	return s
}

// persist dipanggil dengan s.mu terkunci; kegagalan tulis diabaikan (fallback memori).
func (s *store) persist() {
	if s.path == "" {
		return
	}
	if b, err := json.Marshal(s.data); err == nil {
		_ = os.WriteFile(s.path, b, 0o644)
	}
}

func (s *store) add(t Transaksi) Transaksi {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.ID = len(s.data) + 1
	s.data = append(s.data, t)
	s.persist()
	return t
}

func (s *store) laporan(dari, sampai string) Laporan {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := Laporan{Dari: dari, Sampai: sampai}
	for _, t := range s.data {
		// tanggal berformat YYYY-MM-DD sehingga urutan leksikal = urutan kronologis
		if (dari != "" && t.Tanggal < dari) || (sampai != "" && t.Tanggal > sampai) {
			continue
		}
		l.JumlahTransaksi++
		if t.Jenis == jenisPemasukan {
			l.TotalPemasukan += t.Jumlah
		} else {
			l.TotalPengeluaran += t.Jumlah
		}
	}
	l.Saldo = l.TotalPemasukan - l.TotalPengeluaran
	return l
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func validTanggal(s string) bool {
	_, err := time.Parse(layoutTanggal, s)
	return err == nil
}

func (s *store) handleTambah(w http.ResponseWriter, r *http.Request) {
	var t Transaksi
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return
	}
	if !validTanggal(t.Tanggal) {
		writeError(w, http.StatusBadRequest, "tanggal harus berformat YYYY-MM-DD")
		return
	}
	if t.Jenis != jenisPemasukan && t.Jenis != jenisPengeluaran {
		writeError(w, http.StatusBadRequest, "jenis harus pemasukan atau pengeluaran")
		return
	}
	if t.Jumlah <= 0 {
		writeError(w, http.StatusBadRequest, "jumlah harus lebih dari 0")
		return
	}
	writeJSON(w, http.StatusCreated, s.add(t))
}

func (s *store) handleLaporan(w http.ResponseWriter, r *http.Request) {
	dari := r.URL.Query().Get("dari")
	sampai := r.URL.Query().Get("sampai")
	if (dari != "" && !validTanggal(dari)) || (sampai != "" && !validTanggal(sampai)) {
		writeError(w, http.StatusBadRequest, "dari/sampai harus berformat YYYY-MM-DD")
		return
	}
	if dari != "" && sampai != "" && dari > sampai {
		writeError(w, http.StatusBadRequest, "dari tidak boleh setelah sampai")
		return
	}
	writeJSON(w, http.StatusOK, s.laporan(dari, sampai))
}
