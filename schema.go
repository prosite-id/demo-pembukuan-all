package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// SchemaVersion adalah versi skema dokumen JSON yang disimpan di DATA_DIR.
// Naikkan setiap ada perubahan yang tidak kompatibel.
const SchemaVersion = 1

// TipeAkun mengelompokkan akun pada bagan akun (chart of accounts).
type TipeAkun string

const (
	TipeAset       TipeAkun = "aset"
	TipeKewajiban  TipeAkun = "kewajiban"
	TipeEkuitas    TipeAkun = "ekuitas"
	TipePendapatan TipeAkun = "pendapatan"
	TipeBeban      TipeAkun = "beban"
)

// Valid melaporkan apakah tipe termasuk salah satu tipe yang dikenal.
func (t TipeAkun) Valid() bool {
	switch t {
	case TipeAset, TipeKewajiban, TipeEkuitas, TipePendapatan, TipeBeban:
		return true
	}
	return false
}

// SaldoNormalDebit melaporkan apakah saldo normal tipe ini berada di sisi debit.
func (t TipeAkun) SaldoNormalDebit() bool {
	return t == TipeAset || t == TipeBeban
}

// Akun adalah satu entri pada bagan akun. Kode bersifat unik.
type Akun struct {
	Kode string   `json:"kode"`
	Nama string   `json:"nama"`
	Tipe TipeAkun `json:"tipe"`
}

// BarisJurnal adalah satu sisi pencatatan pada sebuah jurnal.
// Nilai dalam rupiah utuh (tanpa pecahan); tepat salah satu dari Debit/Kredit > 0.
type BarisJurnal struct {
	KodeAkun string `json:"kode_akun"`
	Debit    int64  `json:"debit"`
	Kredit   int64  `json:"kredit"`
}

// Jurnal adalah transaksi pembukuan berpasangan (double-entry).
// Tanggal berformat YYYY-MM-DD.
type Jurnal struct {
	ID         string        `json:"id"`
	Tanggal    string        `json:"tanggal"`
	Keterangan string        `json:"keterangan"`
	Baris      []BarisJurnal `json:"baris"`
}

// Basis adalah dokumen akar yang diserialisasi ke file JSON.
type Basis struct {
	Versi  int      `json:"versi"`
	Akun   []Akun   `json:"akun"`
	Jurnal []Jurnal `json:"jurnal"`
}

// Validate memeriksa kelengkapan field akun.
func (a Akun) Validate() error {
	if strings.TrimSpace(a.Kode) == "" {
		return errors.New("kode akun wajib diisi")
	}
	if strings.TrimSpace(a.Nama) == "" {
		return fmt.Errorf("akun %s: nama wajib diisi", a.Kode)
	}
	if !a.Tipe.Valid() {
		return fmt.Errorf("akun %s: tipe %q tidak dikenal", a.Kode, a.Tipe)
	}
	return nil
}

// Validate memeriksa satu baris: nilai tidak negatif dan tepat satu sisi terisi.
func (b BarisJurnal) Validate() error {
	if strings.TrimSpace(b.KodeAkun) == "" {
		return errors.New("kode akun pada baris wajib diisi")
	}
	if b.Debit < 0 || b.Kredit < 0 {
		return fmt.Errorf("baris akun %s: debit/kredit tidak boleh negatif", b.KodeAkun)
	}
	if (b.Debit > 0) == (b.Kredit > 0) {
		return fmt.Errorf("baris akun %s: isi tepat salah satu dari debit atau kredit", b.KodeAkun)
	}
	return nil
}

// Validate memeriksa jurnal: id, tanggal, minimal dua baris, dan total debit = total kredit.
func (j Jurnal) Validate() error {
	if strings.TrimSpace(j.ID) == "" {
		return errors.New("id jurnal wajib diisi")
	}
	if _, err := time.Parse("2006-01-02", j.Tanggal); err != nil {
		return fmt.Errorf("jurnal %s: tanggal harus berformat YYYY-MM-DD", j.ID)
	}
	if len(j.Baris) < 2 {
		return fmt.Errorf("jurnal %s: minimal dua baris", j.ID)
	}
	var debit, kredit int64
	for _, b := range j.Baris {
		if err := b.Validate(); err != nil {
			return fmt.Errorf("jurnal %s: %w", j.ID, err)
		}
		debit += b.Debit
		kredit += b.Kredit
	}
	if debit != kredit {
		return fmt.Errorf("jurnal %s: tidak seimbang (debit %d, kredit %d)", j.ID, debit, kredit)
	}
	return nil
}

// Validate memeriksa seluruh dokumen: versi, keunikan kode akun dan id jurnal,
// serta setiap baris jurnal harus merujuk akun yang ada.
func (d Basis) Validate() error {
	if d.Versi != SchemaVersion {
		return fmt.Errorf("versi skema %d tidak didukung (diharapkan %d)", d.Versi, SchemaVersion)
	}
	akun := make(map[string]struct{}, len(d.Akun))
	for _, a := range d.Akun {
		if err := a.Validate(); err != nil {
			return err
		}
		if _, dup := akun[a.Kode]; dup {
			return fmt.Errorf("kode akun %s duplikat", a.Kode)
		}
		akun[a.Kode] = struct{}{}
	}
	ids := make(map[string]struct{}, len(d.Jurnal))
	for _, j := range d.Jurnal {
		if err := j.Validate(); err != nil {
			return err
		}
		if _, dup := ids[j.ID]; dup {
			return fmt.Errorf("id jurnal %s duplikat", j.ID)
		}
		ids[j.ID] = struct{}{}
		for _, b := range j.Baris {
			if _, ok := akun[b.KodeAkun]; !ok {
				return fmt.Errorf("jurnal %s: akun %s tidak ditemukan", j.ID, b.KodeAkun)
			}
		}
	}
	return nil
}
