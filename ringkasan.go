package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
)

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

// hitungRingkasan membaca transaksi.json di DATA_DIR; berkas tidak ada berarti belum ada transaksi.
func hitungRingkasan() ringkasan {
	var r ringkasan
	b, err := os.ReadFile(filepath.Join(dataDir(), "transaksi.json"))
	if err != nil {
		return r
	}
	var list []transaksi
	if json.Unmarshal(b, &list) != nil {
		return r
	}
	for _, t := range list {
		switch t.Jenis {
		case "pemasukan":
			r.Pemasukan += t.Jumlah
		case "pengeluaran":
			r.Pengeluaran += t.Jumlah
		default:
			continue
		}
		r.JumlahTransaksi++
	}
	r.Saldo = r.Pemasukan - r.Pengeluaran
	return r
}

func handleRingkasan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hitungRingkasan())
}
