package main

import (
	"encoding/json"
	"errors"
	"log"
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

	// Batas agar total tidak meluap int64 (1e12 * 1e5 = 1e17 < 9.2e18) dan penyimpanan terbatas.
	maxJumlah     = 1_000_000_000_000
	maxTransaksi  = 100_000
	maxKeterangan = 200
	maxBodyBytes  = 8 << 10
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

// validasi memeriksa field transaksi; dipakai untuk input maupun data dari file.
func (t Transaksi) validasi() string {
	switch {
	case !validTanggal(t.Tanggal):
		return "tanggal harus berformat YYYY-MM-DD"
	case t.Jenis != jenisPemasukan && t.Jenis != jenisPengeluaran:
		return "jenis harus pemasukan atau pengeluaran"
	case t.Jumlah <= 0 || t.Jumlah > maxJumlah:
		return "jumlah harus antara 1 dan 1000000000000"
	case len(t.Keterangan) > maxKeterangan:
		return "keterangan terlalu panjang"
	}
	return ""
}

func newStore() *store {
	s := &store{}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/tmp/pembukuan-data"
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return s // filesystem tidak bisa ditulis: hanya memori
	}
	path := filepath.Join(dir, "transaksi.json")
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		var data []Transaksi
		if err := json.Unmarshal(b, &data); err != nil || len(data) > maxTransaksi {
			// jangan menimpa file yang tidak terbaca: jalan hanya di memori
			log.Printf("transaksi.json tidak valid, penyimpanan file dinonaktifkan: %v", err)
			return s
		}
		for _, t := range data {
			if msg := t.validasi(); msg != "" {
				log.Printf("transaksi.json berisi data tidak valid (%s), penyimpanan file dinonaktifkan", msg)
				return s
			}
		}
		s.data = data
	case !os.IsNotExist(err):
		log.Printf("gagal membaca transaksi.json, penyimpanan file dinonaktifkan: %v", err)
		return s
	}
	s.path = path
	return s
}

// persist dipanggil dengan s.mu terkunci. Menulis ke file sementara lalu rename agar atomik.
func (s *store) persist() error {
	if s.path == "" {
		return nil
	}
	b, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

var (
	errPenuh  = errors.New("jumlah transaksi sudah mencapai batas")
	errSimpan = errors.New("gagal menyimpan data")
)

func (s *store) add(t Transaksi) (Transaksi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data) >= maxTransaksi {
		return t, errPenuh
	}
	t.ID = len(s.data) + 1
	s.data = append(s.data, t)
	if err := s.persist(); err != nil {
		s.data = s.data[:len(s.data)-1]
		log.Printf("persist gagal: %v", err)
		return t, errSimpan
	}
	return t, nil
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
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&t); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return
	}
	if msg := t.validasi(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	t, err := s.add(t)
	switch {
	case errors.Is(err, errPenuh):
		writeError(w, http.StatusInsufficientStorage, err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	default:
		writeJSON(w, http.StatusCreated, t)
	}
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
