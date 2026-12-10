package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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

type storeData struct {
	Settings Settings `json:"settings"`
	Akun     []Akun   `json:"akun"`
}

type store struct {
	mu   sync.Mutex
	path string // kosong = hanya memori
	data storeData
}

func defaultSettings() Settings {
	return Settings{NamaUsaha: "", MataUang: "IDR", BulanFiskal: 1}
}

// newStore memuat data dari dir; bila dir tidak bisa ditulis, data disimpan di memori.
func newStore(dir string) *store {
	s := &store{data: storeData{Settings: defaultSettings(), Akun: []Akun{}}}
	if dir == "" {
		return s
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return s
	}
	p := filepath.Join(dir, "pembukuan.json")
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &s.data)
		if s.data.Akun == nil {
			s.data.Akun = []Akun{}
		}
	}
	s.path = p
	return s
}

// save harus dipanggil dengan s.mu terkunci.
func (s *store) save() {
	if s.path == "" {
		return
	}
	b, err := json.Marshal(s.data)
	if err != nil {
		return
	}
	if err := os.WriteFile(s.path, b, 0o644); err != nil {
		s.path = "" // filesystem read-only: lanjut di memori
	}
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

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "JSON tidak valid")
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
		if len(in.MataUang) != 3 {
			writeErr(w, http.StatusBadRequest, "mata_uang harus kode 3 huruf")
			return
		}
		if in.BulanFiskal < 1 || in.BulanFiskal > 12 {
			writeErr(w, http.StatusBadRequest, "bulan_awal_fiskal harus 1-12")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.data.Settings = in
		s.save()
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
		in.ID = strings.TrimSpace(in.ID)
		if in.ID == "" {
			writeErr(w, http.StatusBadRequest, "id wajib diisi")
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
		s.data.Akun = append(s.data.Akun, in)
		s.save()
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
				s.data.Akun[i] = in
				s.save()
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
		for i, a := range s.data.Akun {
			if a.ID == id {
				s.data.Akun = append(s.data.Akun[:i], s.data.Akun[i+1:]...)
				s.save()
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "akun tidak ditemukan")
	})
}
