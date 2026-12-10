package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tipePemasukan   = "pemasukan"
	tipePengeluaran = "pengeluaran"
)

// Transaksi adalah satu catatan pembukuan.
type Transaksi struct {
	ID         int    `json:"id"`
	Tanggal    string `json:"tanggal"` // format YYYY-MM-DD
	Tipe       string `json:"tipe"`    // pemasukan | pengeluaran
	Kategori   string `json:"kategori"`
	Keterangan string `json:"keterangan"`
	Jumlah     int64  `json:"jumlah"` // dalam rupiah, > 0
}

type transaksiInput struct {
	Tanggal    string `json:"tanggal"`
	Tipe       string `json:"tipe"`
	Kategori   string `json:"kategori"`
	Keterangan string `json:"keterangan"`
	Jumlah     int64  `json:"jumlah"`
}

func (in *transaksiInput) validate() string {
	in.Kategori = strings.TrimSpace(in.Kategori)
	in.Keterangan = strings.TrimSpace(in.Keterangan)
	if _, err := time.Parse("2006-01-02", in.Tanggal); err != nil {
		return "tanggal harus berformat YYYY-MM-DD"
	}
	if in.Tipe != tipePemasukan && in.Tipe != tipePengeluaran {
		return "tipe harus 'pemasukan' atau 'pengeluaran'"
	}
	if in.Kategori == "" {
		return "kategori wajib diisi"
	}
	if in.Jumlah <= 0 {
		return "jumlah harus lebih besar dari 0"
	}
	return ""
}

var errTidakDitemukan = errors.New("transaksi tidak ditemukan")

// transaksiStore menyimpan transaksi di memori dan, bila path tidak kosong,
// menulisnya ke file JSON. Bila file tidak bisa ditulis, data tetap di memori.
type transaksiStore struct {
	mu     sync.Mutex
	path   string
	nextID int
	items  map[int]Transaksi
}

// newTransaksiStore membuat store di dir. Bila dir kosong atau tidak bisa
// dipakai (mis. filesystem read-only), dicoba /tmp/pembukuan-data lalu memori.
func newTransaksiStore(dir string) *transaksiStore {
	s := &transaksiStore{nextID: 1, items: map[int]Transaksi{}}
	if dir == "" {
		return s
	}
	for _, d := range []string{dir, filepath.Join(os.TempDir(), "pembukuan-data")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			continue
		}
		p := filepath.Join(d, "transaksi.json")
		if err := s.load(p); err != nil {
			continue
		}
		s.path = p
		return s
	}
	return s
}

// load membaca file bila ada, dan memastikan lokasinya bisa ditulis.
func (s *transaksiStore) load(p string) error {
	b, err := os.ReadFile(p)
	switch {
	case err == nil:
		var list []Transaksi
		if err := json.Unmarshal(b, &list); err != nil {
			return err
		}
		for _, t := range list {
			s.items[t.ID] = t
			if t.ID >= s.nextID {
				s.nextID = t.ID + 1
			}
		}
	case errors.Is(err, os.ErrNotExist):
		s.path = p
		if err := s.persist(); err != nil {
			s.path = ""
			return err
		}
	default:
		return err
	}
	return nil
}

// persist menulis semua item secara atomik; pemanggil memegang s.mu.
func (s *transaksiStore) persist() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.sorted(), "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *transaksiStore) sorted() []Transaksi {
	list := make([]Transaksi, 0, len(s.items))
	for _, t := range s.items {
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

func (s *transaksiStore) list(tipe string) []Transaksi {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.sorted()
	if tipe == "" {
		return all
	}
	out := all[:0:0]
	for _, t := range all {
		if t.Tipe == tipe {
			out = append(out, t)
		}
	}
	return out
}

func (s *transaksiStore) get(id int) (Transaksi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.items[id]
	if !ok {
		return Transaksi{}, errTidakDitemukan
	}
	return t, nil
}

func (s *transaksiStore) create(in transaksiInput) (Transaksi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := Transaksi{ID: s.nextID, Tanggal: in.Tanggal, Tipe: in.Tipe, Kategori: in.Kategori, Keterangan: in.Keterangan, Jumlah: in.Jumlah}
	s.items[t.ID] = t
	s.nextID++
	if err := s.persist(); err != nil {
		delete(s.items, t.ID)
		s.nextID--
		return Transaksi{}, err
	}
	return t, nil
}

func (s *transaksiStore) update(id int, in transaksiInput) (Transaksi, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.items[id]
	if !ok {
		return Transaksi{}, errTidakDitemukan
	}
	t := Transaksi{ID: id, Tanggal: in.Tanggal, Tipe: in.Tipe, Kategori: in.Kategori, Keterangan: in.Keterangan, Jumlah: in.Jumlah}
	s.items[id] = t
	if err := s.persist(); err != nil {
		s.items[id] = old
		return Transaksi{}, err
	}
	return t, nil
}

func (s *transaksiStore) delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.items[id]
	if !ok {
		return errTidakDitemukan
	}
	delete(s.items, id)
	if err := s.persist(); err != nil {
		s.items[id] = old
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseID(w http.ResponseWriter, r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "id tidak valid")
		return 0, false
	}
	return id, true
}

func decodeInput(w http.ResponseWriter, r *http.Request) (transaksiInput, bool) {
	var in transaksiInput
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return in, false
	}
	if msg := in.validate(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return in, false
	}
	return in, true
}

func writeStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, errTidakDitemukan) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeError(w, http.StatusInternalServerError, "gagal menyimpan data")
}

// registerTransaksiRoutes memasang endpoint CRUD /api/transaksi pada mux.
func registerTransaksiRoutes(mux *http.ServeMux, s *transaksiStore) {
	mux.HandleFunc("GET /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
		tipe := r.URL.Query().Get("tipe")
		if tipe != "" && tipe != tipePemasukan && tipe != tipePengeluaran {
			writeError(w, http.StatusBadRequest, "tipe harus 'pemasukan' atau 'pengeluaran'")
			return
		}
		writeJSON(w, http.StatusOK, s.list(tipe))
	})

	mux.HandleFunc("POST /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
		in, ok := decodeInput(w, r)
		if !ok {
			return
		}
		t, err := s.create(in)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		w.Header().Set("Location", "/api/transaksi/"+strconv.Itoa(t.ID))
		writeJSON(w, http.StatusCreated, t)
	})

	mux.HandleFunc("GET /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parseID(w, r)
		if !ok {
			return
		}
		t, err := s.get(id)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	})

	mux.HandleFunc("PUT /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parseID(w, r)
		if !ok {
			return
		}
		in, ok := decodeInput(w, r)
		if !ok {
			return
		}
		t, err := s.update(id, in)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, t)
	})

	mux.HandleFunc("DELETE /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := parseID(w, r)
		if !ok {
			return
		}
		if err := s.delete(id); err != nil {
			writeStoreError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
