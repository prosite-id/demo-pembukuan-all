package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	tipePemasukan   = "pemasukan"
	tipePengeluaran = "pengeluaran"

	maxKategori     = 100
	maxKeterangan   = 500
	maxJumlah       = 1_000_000_000_000_000 // 1e15 rupiah
	maxTransaksi    = 10000
	maxBodyBytes    = 64 << 10
	tmpFallbackName = "pembukuan-data"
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
	if utf8.RuneCountInString(in.Kategori) > maxKategori {
		return fmt.Sprintf("kategori maksimal %d karakter", maxKategori)
	}
	if utf8.RuneCountInString(in.Keterangan) > maxKeterangan {
		return fmt.Sprintf("keterangan maksimal %d karakter", maxKeterangan)
	}
	if in.Jumlah <= 0 {
		return "jumlah harus lebih besar dari 0"
	}
	if in.Jumlah > maxJumlah {
		return fmt.Sprintf("jumlah maksimal %d", int64(maxJumlah))
	}
	return ""
}

var (
	errTidakDitemukan = errors.New("transaksi tidak ditemukan")
	errBatasTransaksi = errors.New("jumlah transaksi sudah mencapai batas")
	// errBerkasData menandai berkas data yang ada tetapi rusak atau tak terbaca;
	// berbeda dengan folder yang tidak bisa ditulis, ini tidak boleh dilewati.
	errBerkasData = errors.New("berkas data tidak bisa dibaca")
)

// transaksiStore menyimpan transaksi di memori dan, bila path tidak kosong,
// menulisnya ke file JSON. Bila penulisan gagal, create/update/delete
// membatalkan perubahan dan mengembalikan error.
type transaksiStore struct {
	mu     sync.Mutex
	path   string
	nextID int
	items  map[int]Transaksi
}

// newTransaksiStore membuat store di dir. Bila dir kosong, data hanya di memori.
// Bila folder tidak bisa ditulis (mis. filesystem read-only), dicoba folder
// pribadi di os.TempDir() lalu memori; setiap peralihan dicatat di log.
// Berkas data yang ada tetapi rusak/tak terbaca mengembalikan error.
func newTransaksiStore(dir string) (*transaksiStore, error) {
	if dir == "" {
		return &transaksiStore{nextID: 1, items: map[int]Transaksi{}}, nil
	}
	tmpDir := filepath.Join(os.TempDir(), tmpFallbackName+"-"+strconv.Itoa(os.Getuid()))
	for i, d := range []string{dir, tmpDir} {
		s, err := openTransaksiStore(d, i > 0)
		if err == nil {
			log.Printf("data transaksi disimpan di %s", s.path)
			return s, nil
		}
		if errors.Is(err, errBerkasData) {
			return nil, err
		}
		log.Printf("folder data %s tidak bisa dipakai: %v", d, err)
	}
	log.Printf("PERINGATAN: data transaksi hanya disimpan di memori dan hilang saat server berhenti")
	return &transaksiStore{nextID: 1, items: map[int]Transaksi{}}, nil
}

// openTransaksiStore memuat transaksi.json di d dan memastikan d bisa ditulis.
// Bila private, d harus berupa folder asli bermode 0700 (bukan symlink), agar
// pengguna lain di host bersama tidak bisa menanam atau membaca data.
func openTransaksiStore(d string, private bool) (*transaksiStore, error) {
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	if private {
		fi, err := os.Lstat(d)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			return nil, fmt.Errorf("%s harus folder bermode 0700", d)
		}
	}
	s := &transaksiStore{nextID: 1, items: map[int]Transaksi{}}
	p := filepath.Join(d, "transaksi.json")
	b, err := os.ReadFile(p)
	switch {
	case err == nil:
		var list []Transaksi
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", errBerkasData, p, err)
		}
		for _, t := range list {
			s.items[t.ID] = t
			if t.ID >= s.nextID {
				s.nextID = t.ID + 1
			}
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("%w: %s: %v", errBerkasData, p, err)
	}
	s.path = p
	if err := s.persist(); err != nil {
		return nil, err
	}
	return s, nil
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
	_ = os.Remove(tmp) // sisa penulisan gagal bisa berizin lebih longgar
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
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
	if len(s.items) >= maxTransaksi {
		return Transaksi{}, errBatasTransaksi
	}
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
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	if err == nil {
		// hanya satu nilai JSON yang boleh ada di body
		if err = dec.Decode(&struct{}{}); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("data setelah objek JSON")
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body terlalu besar")
			return in, false
		}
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
	if errors.Is(err, errBatasTransaksi) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	log.Printf("gagal menyimpan transaksi: %v", err)
	writeError(w, http.StatusInternalServerError, "gagal menyimpan data")
}

// requireToken hanya meneruskan request dengan header "Authorization: Bearer <token>".
// Bila token kosong (API_TOKEN belum diatur), API menolak semua request.
func requireToken(token string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			writeError(w, http.StatusServiceUnavailable, "autentikasi belum dikonfigurasi (API_TOKEN)")
			return
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "token tidak valid")
			return
		}
		next(w, r)
	}
}

// registerTransaksiRoutes memasang endpoint CRUD /api/transaksi pada mux,
// semuanya dilindungi bearer token.
func registerTransaksiRoutes(mux *http.ServeMux, s *transaksiStore, token string) {
	handle := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, requireToken(token, h))
	}
	handle("GET /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
		tipe := r.URL.Query().Get("tipe")
		if tipe != "" && tipe != tipePemasukan && tipe != tipePengeluaran {
			writeError(w, http.StatusBadRequest, "tipe harus 'pemasukan' atau 'pengeluaran'")
			return
		}
		writeJSON(w, http.StatusOK, s.list(tipe))
	})

	handle("POST /api/transaksi", func(w http.ResponseWriter, r *http.Request) {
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

	handle("GET /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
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

	handle("PUT /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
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

	handle("DELETE /api/transaksi/{id}", func(w http.ResponseWriter, r *http.Request) {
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
