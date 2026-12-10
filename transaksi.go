package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	jenisPemasukan   = "pemasukan"
	jenisPengeluaran = "pengeluaran"

	maxKeterangan = 200
	maxKategori   = 50
	maxBodyBytes  = 1 << 14
)

type Transaksi struct {
	ID         int       `json:"id"`
	Tanggal    string    `json:"tanggal"`
	Jenis      string    `json:"jenis"`
	Kategori   string    `json:"kategori"`
	Keterangan string    `json:"keterangan"`
	Jumlah     int64     `json:"jumlah"`
	DibuatPada time.Time `json:"dibuatPada"`
}

type transaksiInput struct {
	Tanggal    string `json:"tanggal"`
	Jenis      string `json:"jenis"`
	Kategori   string `json:"kategori"`
	Keterangan string `json:"keterangan"`
	Jumlah     int64  `json:"jumlah"`
}

// validate merapikan input dan mengembalikan pesan kesalahan untuk pengguna.
func (in *transaksiInput) validate() error {
	in.Kategori = strings.TrimSpace(in.Kategori)
	in.Keterangan = strings.TrimSpace(in.Keterangan)

	if _, err := time.Parse("2006-01-02", in.Tanggal); err != nil {
		return errors.New("tanggal harus berformat YYYY-MM-DD")
	}
	if in.Jenis != jenisPemasukan && in.Jenis != jenisPengeluaran {
		return errors.New("jenis harus pemasukan atau pengeluaran")
	}
	if in.Keterangan == "" {
		return errors.New("keterangan wajib diisi")
	}
	if utf8.RuneCountInString(in.Keterangan) > maxKeterangan {
		return errors.New("keterangan terlalu panjang")
	}
	if utf8.RuneCountInString(in.Kategori) > maxKategori {
		return errors.New("kategori terlalu panjang")
	}
	if in.Jumlah <= 0 {
		return errors.New("jumlah harus lebih dari 0")
	}
	return nil
}

// store menyimpan transaksi di memori dan, bila path terisi, di file JSON.
type store struct {
	mu    sync.Mutex
	path  string
	items []Transaksi
	next  int
}

// newStore membuka penyimpanan di dir. Bila dir kosong atau tidak bisa
// ditulis, dicoba /tmp/pembukuan-data lalu jatuh ke memori saja.
func newStore(dir string) *store {
	s := &store{next: 1, items: []Transaksi{}}
	if dir == "" {
		return s
	}
	for _, d := range []string{dir, filepath.Join(os.TempDir(), "pembukuan-data")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			continue
		}
		path := filepath.Join(d, "transaksi.json")
		if err := s.load(path); err != nil {
			continue
		}
		if err := s.save(path); err != nil {
			continue
		}
		s.path = path
		return s
	}
	log.Printf("penyimpanan file tidak tersedia, memakai memori")
	return s
}

func (s *store) load(path string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var items []Transaksi
	if err := json.Unmarshal(b, &items); err != nil {
		return err
	}
	s.items = items
	for _, it := range items {
		if it.ID >= s.next {
			s.next = it.ID + 1
		}
	}
	return nil
}

func (s *store) save(path string) error {
	b, err := json.MarshalIndent(s.items, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *store) list() []Transaksi {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Transaksi{}, s.items...)
}

func (s *store) add(in transaksiInput) Transaksi {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := Transaksi{
		ID:         s.next,
		Tanggal:    in.Tanggal,
		Jenis:      in.Jenis,
		Kategori:   in.Kategori,
		Keterangan: in.Keterangan,
		Jumlah:     in.Jumlah,
		DibuatPada: time.Now().UTC(),
	}
	s.next++
	s.items = append(s.items, t)
	s.persist()
	return t
}

func (s *store) remove(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, it := range s.items {
		if it.ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			s.persist()
			return true
		}
	}
	return false
}

// persist dipanggil dengan s.mu terkunci; kegagalan hanya dicatat agar data
// tetap tersedia di memori.
func (s *store) persist() {
	if s.path == "" {
		return
	}
	if err := s.save(s.path); err != nil {
		log.Printf("gagal menyimpan transaksi: %v", err)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *store) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.list())
	})

	mux.HandleFunc("POST /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var in transaksiInput
		if err := dec.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "body JSON tidak valid")
			return
		}
		if err := in.validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, s.add(in))
	})

	mux.HandleFunc("DELETE /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || !s.remove(id) {
			writeError(w, http.StatusNotFound, "transaksi tidak ditemukan")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
