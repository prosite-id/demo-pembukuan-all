package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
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
	jenisPemasukan   = "pemasukan"
	jenisPengeluaran = "pengeluaran"

	// Batas agar total/saldo tidak overflow dan tetap presisi di JS:
	// maxTransaksi * maxJumlah (1e4 * 1e11 = 1e15) < 2^53.
	maxJumlah     = 100_000_000_000
	maxTransaksi  = 10_000
	maxKeterangan = 200

	defaultLimit = 50
	maxLimit     = 200
)

type Transaction struct {
	ID         int    `json:"id"`
	Tanggal    string `json:"tanggal"`
	Keterangan string `json:"keterangan"`
	Jenis      string `json:"jenis"`
	Jumlah     int64  `json:"jumlah"`
}

// transactionInput adalah body POST; ID dan field tak dikenal ditolak.
type transactionInput struct {
	Tanggal    string `json:"tanggal"`
	Keterangan string `json:"keterangan"`
	Jenis      string `json:"jenis"`
	Jumlah     int64  `json:"jumlah"`
}

var (
	errStoreRusak = errors.New("penyimpanan data rusak")
	errStoreFull  = errors.New("batas jumlah transaksi tercapai")
)

// validate memeriksa dan merapikan t; dipakai untuk input POST maupun data dari file.
func (t *Transaction) validate() error {
	t.Keterangan = strings.TrimSpace(t.Keterangan)
	if _, err := time.Parse("2006-01-02", t.Tanggal); err != nil {
		return errors.New("tanggal harus berformat YYYY-MM-DD")
	}
	if t.Keterangan == "" {
		return errors.New("keterangan wajib diisi")
	}
	if utf8.RuneCountInString(t.Keterangan) > maxKeterangan {
		return fmt.Errorf("keterangan maksimal %d karakter", maxKeterangan)
	}
	if t.Jenis != jenisPemasukan && t.Jenis != jenisPengeluaran {
		return errors.New("jenis harus pemasukan atau pengeluaran")
	}
	if t.Jumlah <= 0 || t.Jumlah > maxJumlah {
		return fmt.Errorf("jumlah harus antara 1 dan %d", int64(maxJumlah))
	}
	return nil
}

// store menyimpan transaksi di memori dan, bila path tersedia, di file JSON.
type store struct {
	mu      sync.Mutex
	path    string
	loadErr error // file data tidak bisa dibaca/valid; store menolak akses agar file tidak tertimpa
	list    []Transaction
}

func dataDir() string {
	if dir := os.Getenv("DATA_DIR"); dir != "" {
		return dir
	}
	return "data"
}

// newStore memuat data dari dir; bila dir tidak bisa dipakai, dicoba
// /tmp/pembukuan-data, dan bila gagal juga data hanya disimpan di memori.
func newStore(dir string) *store {
	fallback := filepath.Join(os.TempDir(), "pembukuan-data")
	for _, d := range []string{dir, fallback} {
		s, err := openStore(d)
		if err != nil {
			log.Printf("penyimpanan %s tidak dapat dipakai: %v", d, err)
			continue
		}
		if d != dir {
			log.Printf("PERINGATAN: memakai direktori cadangan %s; data bisa hilang saat restart", d)
		}
		return s
	}
	log.Printf("PERINGATAN: data hanya disimpan di memori dan hilang saat restart")
	return &store{}
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return nil, err
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())

	s := &store{path: filepath.Join(dir, "transactions.json")}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := s.load(data); err != nil {
		log.Printf("ERROR: %s tidak valid, akses transaksi ditolak sampai file diperbaiki: %v", s.path, err)
		s.loadErr = fmt.Errorf("%w: %v", errStoreRusak, err)
		s.list = nil
	}
	return s, nil
}

func (s *store) load(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, &s.list); err != nil {
		return err
	}
	seen := make(map[int]bool, len(s.list))
	for i := range s.list {
		t := &s.list[i]
		if err := t.validate(); err != nil {
			return fmt.Errorf("transaksi ke-%d: %w", i+1, err)
		}
		if t.ID <= 0 || seen[t.ID] {
			return fmt.Errorf("transaksi ke-%d: id tidak valid atau ganda", i+1)
		}
		seen[t.ID] = true
	}
	return nil
}

func (s *store) all() ([]Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	return append([]Transaction(nil), s.list...), nil
}

// add menambah transaksi; memori hanya berubah bila penulisan ke disk berhasil,
// sehingga respons error tidak meninggalkan transaksi dan retry tidak menggandakan.
func (s *store) add(in transactionInput) (Transaction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return Transaction{}, s.loadErr
	}
	if len(s.list) >= maxTransaksi {
		return Transaction{}, errStoreFull
	}
	t := Transaction{Tanggal: in.Tanggal, Keterangan: in.Keterangan, Jenis: in.Jenis, Jumlah: in.Jumlah}
	for _, e := range s.list {
		if e.ID > t.ID {
			t.ID = e.ID
		}
	}
	t.ID++
	next := append(append([]Transaction(nil), s.list...), t)
	if s.path != "" {
		if err := writeFileAtomic(s.path, next); err != nil {
			return Transaction{}, err
		}
	}
	s.list = next
	return t, nil
}

// writeFileAtomic menulis ke berkas sementara di direktori yang sama lalu rename.
func writeFileAtomic(path string, list []Transaction) error {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "transactions-*.tmp") // izin 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op bila rename berhasil
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

type transactionsResponse struct {
	Transaksi   []Transaction `json:"transaksi"`
	Total       int           `json:"total"` // jumlah transaksi sesuai filter (seluruh halaman)
	Limit       int           `json:"limit"`
	Offset      int           `json:"offset"`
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

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errStoreRusak):
		writeError(w, http.StatusServiceUnavailable, "penyimpanan data rusak, hubungi administrator")
	case errors.Is(err, errStoreFull):
		writeError(w, http.StatusConflict, err.Error())
	default:
		log.Printf("ERROR: gagal menyimpan transaksi: %v", err)
		writeError(w, http.StatusInternalServerError, "gagal menyimpan transaksi")
	}
}

// intParam membaca parameter query bilangan bulat dalam [lo, hi]; kosong = def.
func intParam(r *http.Request, name string, def, lo, hi int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, fmt.Errorf("%s harus bilangan antara %d dan %d", name, lo, hi)
	}
	return n, nil
}

// listHandler: GET /api/transactions?jenis=&q=&limit=&offset= — terbaru lebih dulu.
// Total dan saldo dihitung atas seluruh hasil filter, bukan hanya halaman ini.
func (s *store) listHandler(w http.ResponseWriter, r *http.Request) {
	jenis := r.URL.Query().Get("jenis")
	if jenis != "" && jenis != jenisPemasukan && jenis != jenisPengeluaran {
		writeError(w, http.StatusBadRequest, "jenis tidak valid")
		return
	}
	limit, err := intParam(r, "limit", defaultLimit, 1, maxLimit)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	offset, err := intParam(r, "offset", 0, 0, maxTransaksi)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	all, err := s.all()
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var matched []Transaction
	resp := transactionsResponse{Transaksi: []Transaction{}, Limit: limit, Offset: offset}
	for _, t := range all {
		if jenis != "" && t.Jenis != jenis {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Keterangan), q) {
			continue
		}
		matched = append(matched, t)
		if t.Jenis == jenisPemasukan {
			resp.Pemasukan += t.Jumlah
		} else {
			resp.Pengeluaran += t.Jumlah
		}
	}
	resp.Saldo = resp.Pemasukan - resp.Pengeluaran
	resp.Total = len(matched)
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if a.Tanggal != b.Tanggal {
			return a.Tanggal > b.Tanggal
		}
		return a.ID > b.ID
	})
	if offset < len(matched) {
		resp.Transaksi = matched[offset:min(offset+limit, len(matched))]
	}
	writeJSON(w, http.StatusOK, resp)
}

func isJSONContentType(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// createHandler: POST /api/transactions. Wajib Content-Type application/json
// (form lintas-situs tidak bisa mengirimnya tanpa preflight CORS).
func (s *store) createHandler(w http.ResponseWriter, r *http.Request) {
	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<14)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in transactionInput
	if err := dec.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return
	}
	t := Transaction{Tanggal: in.Tanggal, Keterangan: in.Keterangan, Jenis: in.Jenis, Jumlah: in.Jumlah}
	if err := t.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in.Keterangan = t.Keterangan
	created, err := s.add(in)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}
