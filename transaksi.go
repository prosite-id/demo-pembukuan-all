package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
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

	// maxJumlah (Rp 100 miliar) × maxTransaksi = 1e15 < 2^53 (~9,007e15),
	// sehingga total/saldo hasil penjumlahan di JS tetap tepat.
	maxJumlah    = 100_000_000_000
	maxTransaksi = 10000

	dirPerm  = 0o700
	filePerm = 0o600
)

var errPenuh = errors.New("jumlah transaksi sudah mencapai batas maksimum")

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
	if in.Jumlah > maxJumlah {
		return errors.New("jumlah melebihi batas maksimum")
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

// newMemStore membuat penyimpanan yang hanya hidup di memori.
func newMemStore() *store {
	return &store{next: 1, items: []Transaksi{}}
}

// newStore membuka penyimpanan di dir. Bila dir kosong dipakai memori saja.
// Bila dir tidak bisa ditulis, dicoba /tmp/pembukuan-data lalu memori (dengan
// log peringatan). File data yang ada tetapi tidak bisa dibaca atau rusak
// mengembalikan error, tidak diam-diam diganti lokasi lain.
func newStore(dir string) (*store, error) {
	s := newMemStore()
	if dir == "" {
		return s, nil
	}
	for _, d := range []string{dir, filepath.Join(os.TempDir(), "pembukuan-data")} {
		if err := os.MkdirAll(d, dirPerm); err != nil {
			log.Printf("PERINGATAN: direktori data %s tidak bisa dibuat: %v", d, err)
			continue
		}
		path := filepath.Join(d, "transaksi.json")
		if err := s.load(path); err != nil {
			return nil, fmt.Errorf("membaca %s: %w", path, err)
		}
		if err := s.save(path); err != nil {
			log.Printf("PERINGATAN: %s tidak bisa ditulis: %v", path, err)
			continue
		}
		s.path = path
		return s, nil
	}
	log.Printf("PERINGATAN: penyimpanan file tidak tersedia, data hanya di memori dan hilang saat restart")
	return s, nil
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
	if items == nil {
		items = []Transaksi{}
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
	if err := os.WriteFile(tmp, b, filePerm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *store) list() []Transaksi {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Transaksi{}, s.items...)
}

// add menambah transaksi. Bila penulisan ke file gagal, perubahan di memori
// dibatalkan dan error dikembalikan.
func (s *store) add(in transaksiInput) (Transaksi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= maxTransaksi {
		return Transaksi{}, errPenuh
	}
	t := Transaksi{
		ID:         s.next,
		Tanggal:    in.Tanggal,
		Jenis:      in.Jenis,
		Kategori:   in.Kategori,
		Keterangan: in.Keterangan,
		Jumlah:     in.Jumlah,
		DibuatPada: time.Now().UTC(),
	}
	prev := s.items
	s.items = append(prev[:len(prev):len(prev)], t)
	if err := s.persist(); err != nil {
		s.items = prev
		return Transaksi{}, err
	}
	s.next++
	return t, nil
}

// remove menghapus transaksi; ok false bila id tidak ada. Bila penulisan ke
// file gagal, perubahan di memori dibatalkan dan error dikembalikan.
func (s *store) remove(id int) (ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, it := range s.items {
		if it.ID != id {
			continue
		}
		prev := s.items
		next := make([]Transaksi, 0, len(prev)-1)
		next = append(append(next, prev[:i]...), prev[i+1:]...)
		s.items = next
		if err := s.persist(); err != nil {
			s.items = prev
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// persist dipanggil dengan s.mu terkunci.
func (s *store) persist() error {
	if s.path == "" {
		return nil
	}
	return s.save(s.path)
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
		// Hanya application/json: form lintas situs (text/plain) tidak boleh
		// bisa membuat transaksi.
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		var in transaksiInput
		if err := dec.Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "body JSON tidak valid")
			return
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "body JSON tidak valid")
			return
		}
		if err := in.validate(); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		t, err := s.add(in)
		if errors.Is(err, errPenuh) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			log.Printf("gagal menyimpan transaksi: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal menyimpan transaksi")
			return
		}
		writeJSON(w, http.StatusCreated, t)
	})

	mux.HandleFunc("DELETE /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeError(w, http.StatusNotFound, "transaksi tidak ditemukan")
			return
		}
		ok, err := s.remove(id)
		if err != nil {
			log.Printf("gagal menyimpan transaksi: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal menyimpan transaksi")
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, "transaksi tidak ditemukan")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
