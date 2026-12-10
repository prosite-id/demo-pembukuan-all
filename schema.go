package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// SchemaVersion adalah versi skema dokumen JSON yang disimpan di DATA_DIR.
// Naikkan setiap ada perubahan yang tidak kompatibel.
const SchemaVersion = 1

// Batas ukuran. MaxNilai * MaxBarisPerJurnal (1e17) jauh di bawah MaxInt64,
// sehingga penjumlahan debit/kredit per jurnal tidak mungkin meluap.
// Handler HTTP tetap harus membatasi body dengan http.MaxBytesReader.
const (
	MaxNilai             int64 = 1e15 // rupiah per baris
	MaxBarisPerJurnal          = 100
	MaxAkun                    = 1000
	MaxJurnal                  = 100000
	MaxPanjangKode             = 32  // Akun.Kode, Jurnal.ID, BarisJurnal.KodeAkun
	MaxPanjangNama             = 100 // karakter (rune)
	MaxPanjangKeterangan       = 500 // karakter (rune)
)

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
//
// Keputusan desain: satu dokumen = satu perusahaan (sesuai README), sehingga
// tidak ada field organisasi/pemilik. Bila kelak multi-organisasi, tambahkan
// identitas organisasi pada Basis (atau satu dokumen per organisasi) dan naikkan
// SchemaVersion; pemeriksaan kepemilikan lintas organisasi harus berdasar itu.
type Basis struct {
	Versi  int      `json:"versi"`
	Akun   []Akun   `json:"akun"`
	Jurnal []Jurnal `json:"jurnal"`
}

// validPengenal melaporkan apakah s berupa pengenal yang sah: 1..MaxPanjangKode
// karakter dari [A-Za-z0-9._-]. Ini menolak spasi, karakter kontrol, dan
// karakter non-ASCII sehingga pembandingan duplikat tidak bisa dilewati.
func validPengenal(s string) bool {
	if s == "" || len(s) > MaxPanjangKode {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// validTeks memeriksa teks bebas: UTF-8 sah, tanpa karakter kontrol,
// dan paling banyak maks karakter.
func validTeks(s string, maks int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maks {
		return false
	}
	// Tolak karakter kontrol (Cc) dan format (Cf, mis. bidi/zero-width) agar teks
	// tidak bisa tampak identik dengan teks lain.
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
}

// Validate memeriksa kelengkapan dan batas field akun.
func (a Akun) Validate() error {
	if a.Kode == "" {
		return errors.New("kode akun wajib diisi")
	}
	if !validPengenal(a.Kode) {
		return fmt.Errorf("kode akun %q tidak valid (maks %d karakter dari A-Z a-z 0-9 . _ -)", a.Kode, MaxPanjangKode)
	}
	if strings.TrimSpace(a.Nama) == "" {
		return fmt.Errorf("akun %s: nama wajib diisi", a.Kode)
	}
	if !validTeks(a.Nama, MaxPanjangNama) {
		return fmt.Errorf("akun %s: nama tidak valid (maks %d karakter, tanpa karakter kontrol)", a.Kode, MaxPanjangNama)
	}
	if !a.Tipe.Valid() {
		return fmt.Errorf("akun %s: tipe %q tidak dikenal", a.Kode, a.Tipe)
	}
	return nil
}

// Validate memeriksa satu baris: nilai tidak negatif, tidak melebihi MaxNilai,
// dan tepat satu sisi terisi.
func (b BarisJurnal) Validate() error {
	if b.KodeAkun == "" {
		return errors.New("kode akun pada baris wajib diisi")
	}
	if !validPengenal(b.KodeAkun) {
		return fmt.Errorf("kode akun pada baris %q tidak valid", b.KodeAkun)
	}
	if b.Debit < 0 || b.Kredit < 0 {
		return fmt.Errorf("baris akun %s: debit/kredit tidak boleh negatif", b.KodeAkun)
	}
	if b.Debit > MaxNilai || b.Kredit > MaxNilai {
		return fmt.Errorf("baris akun %s: debit/kredit melebihi batas %d", b.KodeAkun, MaxNilai)
	}
	if (b.Debit > 0) == (b.Kredit > 0) {
		return fmt.Errorf("baris akun %s: isi tepat salah satu dari debit atau kredit", b.KodeAkun)
	}
	return nil
}

// Validate memeriksa jurnal: id, tanggal, keterangan, jumlah baris (2..MaxBarisPerJurnal),
// dan total debit = total kredit.
func (j Jurnal) Validate() error {
	if j.ID == "" {
		return errors.New("id jurnal wajib diisi")
	}
	if !validPengenal(j.ID) {
		return fmt.Errorf("id jurnal %q tidak valid (maks %d karakter dari A-Z a-z 0-9 . _ -)", j.ID, MaxPanjangKode)
	}
	if _, err := time.Parse("2006-01-02", j.Tanggal); err != nil {
		return fmt.Errorf("jurnal %s: tanggal harus berformat YYYY-MM-DD", j.ID)
	}
	if !validTeks(j.Keterangan, MaxPanjangKeterangan) {
		return fmt.Errorf("jurnal %s: keterangan tidak valid (maks %d karakter, tanpa karakter kontrol)", j.ID, MaxPanjangKeterangan)
	}
	if len(j.Baris) < 2 {
		return fmt.Errorf("jurnal %s: minimal dua baris", j.ID)
	}
	if len(j.Baris) > MaxBarisPerJurnal {
		return fmt.Errorf("jurnal %s: maksimal %d baris", j.ID, MaxBarisPerJurnal)
	}
	// Tiap baris <= MaxNilai dan <= MaxBarisPerJurnal baris, jadi jumlah tidak meluap.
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
	if len(d.Akun) > MaxAkun {
		return fmt.Errorf("jumlah akun melebihi batas %d", MaxAkun)
	}
	if len(d.Jurnal) > MaxJurnal {
		return fmt.Errorf("jumlah jurnal melebihi batas %d", MaxJurnal)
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
