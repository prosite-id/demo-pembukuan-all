package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Settings adalah pengaturan dasar pembukuan.
type Settings struct {
	NamaUsaha   string `json:"nama_usaha"`
	MataUang    string `json:"mata_uang"`
	BulanFiskal int    `json:"bulan_awal_fiskal"`
}

// Akun adalah satu akun pada bagan akun.
type Akun struct {
	ID       string `json:"id"`
	Nama     string `json:"nama"`
	Kategori string `json:"kategori"`
}

var kategoriValid = map[string]bool{
	"aset": true, "kewajiban": true, "ekuitas": true, "pendapatan": true, "beban": true,
}

const (
	maxNama      = 100
	maxNamaUsaha = 200
	maxAkun      = 1000
	maxBody      = 64 << 10
)

var (
	idRe       = regexp.MustCompile(`^[A-Za-z0-9.-]{1,32}$`)
	mataUangRe = regexp.MustCompile(`^[A-Z]{3}$`)
)

type storeData struct {
	Settings Settings `json:"settings"`
	Akun     []Akun   `json:"akun"`
}

type store struct {
	mu      sync.Mutex
	path    string // kosong = hanya memori
	loadErr error  // file ada tetapi tidak terbaca/rusak: jangan ditimpa
	data    storeData
}

func defaultSettings() Settings {
	return Settings{NamaUsaha: "", MataUang: "IDR", BulanFiskal: 1}
}

// newStore memuat data dari dir; bila dir tidak bisa dibuat, data disimpan di memori.
func newStore(dir string) *store {
	s := &store{data: storeData{Settings: defaultSettings(), Akun: []Akun{}}}
	if dir == "" {
		return s
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return s
	}
	p := filepath.Join(dir, "pembukuan.json")
	s.path = p
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return s
	}
	if err != nil {
		s.loadErr = err
		return s
	}
	var d storeData
	if err := json.Unmarshal(b, &d); err != nil {
		s.loadErr = err
		return s
	}
	if d.Akun == nil {
		d.Akun = []Akun{}
	}
	s.data = d
	return s
}

// commit menyimpan d lalu baru menggantikan s.data bila berhasil.
// Harus dipanggil dengan s.mu terkunci.
func (s *store) commit(d storeData) error {
	if s.loadErr != nil {
		return s.loadErr
	}
	if s.path != "" {
		if err := writeAtomic(s.path, d); err != nil {
			return err
		}
	}
	s.data = d
	return nil
}

// writeAtomic menulis ke file sementara (0600) di direktori yang sama lalu rename.
func writeAtomic(path string, d storeData) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "pembukuan-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func (s *store) clone() storeData {
	d := s.data
	d.Akun = append([]Akun{}, s.data.Akun...)
	return d
}

func dataDir() string {
	if d := os.Getenv("DATA_DIR"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "pembukuan-data")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func saveErr(w http.ResponseWriter) {
	writeErr(w, http.StatusInternalServerError, "gagal menyimpan data")
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, e := dec.Token(); e != io.EOF {
			err = errors.New("data sisa setelah objek JSON")
		}
	}
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "body terlalu besar")
		} else {
			writeErr(w, http.StatusBadRequest, "JSON tidak valid")
		}
		return false
	}
	return true
}

func validAkun(a *Akun) string {
	a.Nama = strings.TrimSpace(a.Nama)
	a.Kategori = strings.ToLower(strings.TrimSpace(a.Kategori))
	if a.Nama == "" {
		return "nama wajib diisi"
	}
	if utf8.RuneCountInString(a.Nama) > maxNama {
		return "nama maksimal 100 karakter"
	}
	if !kategoriValid[a.Kategori] {
		return "kategori harus salah satu dari aset, kewajiban, ekuitas, pendapatan, beban"
	}
	return ""
}

func (s *store) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, http.StatusOK, s.data.Settings)
	})
	mux.HandleFunc("PUT /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var in Settings
		if !decode(w, r, &in) {
			return
		}
		in.NamaUsaha = strings.TrimSpace(in.NamaUsaha)
		in.MataUang = strings.ToUpper(strings.TrimSpace(in.MataUang))
		if utf8.RuneCountInString(in.NamaUsaha) > maxNamaUsaha {
			writeErr(w, http.StatusBadRequest, "nama_usaha maksimal 200 karakter")
			return
		}
		if !mataUangRe.MatchString(in.MataUang) {
			writeErr(w, http.StatusBadRequest, "mata_uang harus kode 3 huruf")
			return
		}
		if in.BulanFiskal < 1 || in.BulanFiskal > 12 {
			writeErr(w, http.StatusBadRequest, "bulan_awal_fiskal harus 1-12")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		next := s.clone()
		next.Settings = in
		if err := s.commit(next); err != nil {
			saveErr(w)
			return
		}
		writeJSON(w, http.StatusOK, in)
	})

	mux.HandleFunc("GET /api/akun", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := append([]Akun{}, s.data.Akun...)
		sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("POST /api/akun", func(w http.ResponseWriter, r *http.Request) {
		var in Akun
		if !decode(w, r, &in) {
			return
		}
		if !idRe.MatchString(in.ID) {
			writeErr(w, http.StatusBadRequest, "id harus 1-32 karakter dari huruf, angka, titik, atau strip")
			return
		}
		if msg := validAkun(&in); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, a := range s.data.Akun {
			if a.ID == in.ID {
				writeErr(w, http.StatusConflict, "id akun sudah ada")
				return
			}
		}
		if len(s.data.Akun) >= maxAkun {
			writeErr(w, http.StatusUnprocessableEntity, "jumlah akun mencapai batas maksimal")
			return
		}
		next := s.clone()
		next.Akun = append(next.Akun, in)
		if err := s.commit(next); err != nil {
			saveErr(w)
			return
		}
		writeJSON(w, http.StatusCreated, in)
	})
	mux.HandleFunc("PUT /api/akun/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in Akun
		if !decode(w, r, &in) {
			return
		}
		in.ID = r.PathValue("id")
		if msg := validAkun(&in); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, a := range s.data.Akun {
			if a.ID == in.ID {
				next := s.clone()
				next.Akun[i] = in
				if err := s.commit(next); err != nil {
					saveErr(w)
					return
				}
				writeJSON(w, http.StatusOK, in)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "akun tidak ditemukan")
	})
	mux.HandleFunc("DELETE /api/akun/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		s.mu.Lock()
		defer s.mu.Unlock()
		for i := range s.data.Akun {
			if s.data.Akun[i].ID == id {
				next := s.clone()
				next.Akun = append(next.Akun[:i], next.Akun[i+1:]...)
				if err := s.commit(next); err != nil {
					saveErr(w)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "akun tidak ditemukan")
	})
}
