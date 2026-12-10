package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Settings adalah pengaturan dasar usaha.
type Settings struct {
	NamaUsaha string `json:"nama_usaha"`
	MataUang  string `json:"mata_uang"`
	BulanAwal int    `json:"bulan_awal_tahun_fiskal"`
}

var defaultSettings = Settings{NamaUsaha: "", MataUang: "IDR", BulanAwal: 1}

var allowedCurrencies = map[string]bool{"IDR": true, "USD": true, "EUR": true, "SGD": true}

func (s *Settings) validate() string {
	s.NamaUsaha = strings.TrimSpace(s.NamaUsaha)
	if len(s.NamaUsaha) > 100 {
		return "nama_usaha maksimal 100 karakter"
	}
	if !allowedCurrencies[s.MataUang] {
		return "mata_uang tidak didukung"
	}
	if s.BulanAwal < 1 || s.BulanAwal > 12 {
		return "bulan_awal_tahun_fiskal harus 1-12"
	}
	return ""
}

// settingsStore menyimpan pengaturan di file JSON; bila tidak bisa ditulis, tetap di memori.
type settingsStore struct {
	mu   sync.Mutex
	path string
	data Settings
}

func newSettingsStore() *settingsStore {
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "pembukuan-data")
	}
	st := &settingsStore{data: defaultSettings}
	if err := os.MkdirAll(dir, 0o755); err == nil {
		st.path = filepath.Join(dir, "settings.json")
		if b, err := os.ReadFile(st.path); err == nil {
			var s Settings
			if json.Unmarshal(b, &s) == nil && s.validate() == "" {
				st.data = s
			}
		}
	}
	return st
}

func (st *settingsStore) get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.data
}

func (st *settingsStore) set(s Settings) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.data = s
	if st.path == "" {
		return
	}
	if b, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(st.path, b, 0o644)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (st *settingsStore) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, st.get())
	})
	mux.HandleFunc("PUT /api/settings", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
		var s Settings
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON tidak valid"})
			return
		}
		if msg := s.validate(); msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		st.set(s)
		writeJSON(w, http.StatusOK, s)
	})
}
