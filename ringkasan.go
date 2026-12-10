package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
)

// maksUkuranTransaksi membatasi ukuran transaksi.json yang dibaca per permintaan.
const maksUkuranTransaksi = 10 << 20

type transaksi struct {
	Jenis  string `json:"jenis"` // "pemasukan" atau "pengeluaran"
	Jumlah int64  `json:"jumlah"`
}

type ringkasan struct {
	Pemasukan       int64 `json:"pemasukan"`
	Pengeluaran     int64 `json:"pengeluaran"`
	Saldo           int64 `json:"saldo"`
	JumlahTransaksi int   `json:"jumlah_transaksi"`
}

func dataDir() string {
	if d := os.Getenv("DATA_DIR"); d != "" {
		return d
	}
	return "/tmp/pembukuan-data"
}

func tambah(total, n int64) (int64, error) {
	if n > math.MaxInt64-total {
		return 0, errors.New("total melebihi batas")
	}
	return total + n, nil
}

// hitungRingkasan membaca transaksi.json di DATA_DIR. Berkas tidak ada berarti
// belum ada transaksi; galat lain (I/O, JSON rusak, jumlah tidak valid) dikembalikan.
func hitungRingkasan() (ringkasan, error) {
	var r ringkasan
	f, err := os.Open(filepath.Join(dataDir(), "transaksi.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer f.Close()

	b, err := io.ReadAll(io.LimitReader(f, maksUkuranTransaksi+1))
	if err != nil {
		return r, err
	}
	if len(b) > maksUkuranTransaksi {
		return r, errors.New("transaksi.json terlalu besar")
	}
	var list []transaksi
	if err := json.Unmarshal(b, &list); err != nil {
		return r, fmt.Errorf("transaksi.json tidak valid: %w", err)
	}
	for i, t := range list {
		if t.Jenis != "pemasukan" && t.Jenis != "pengeluaran" {
			continue
		}
		if t.Jumlah < 0 {
			return ringkasan{}, fmt.Errorf("transaksi ke-%d: jumlah negatif", i)
		}
		if t.Jenis == "pemasukan" {
			r.Pemasukan, err = tambah(r.Pemasukan, t.Jumlah)
		} else {
			r.Pengeluaran, err = tambah(r.Pengeluaran, t.Jumlah)
		}
		if err != nil {
			return ringkasan{}, err
		}
		r.JumlahTransaksi++
	}
	r.Saldo = r.Pemasukan - r.Pengeluaran
	return r, nil
}

func handleRingkasan(w http.ResponseWriter, r *http.Request) {
	res, err := hitungRingkasan()
	if err != nil {
		log.Printf("ringkasan: %v", err)
		http.Error(w, "gagal membaca data transaksi", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}
