package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func basisContoh() Basis {
	return Basis{
		Versi: SchemaVersion,
		Akun: []Akun{
			{Kode: "1-100", Nama: "Kas", Tipe: TipeAset},
			{Kode: "4-100", Nama: "Pendapatan Jasa", Tipe: TipePendapatan},
		},
		Jurnal: []Jurnal{{
			ID:         "J-001",
			Tanggal:    "2026-12-01",
			Keterangan: "Penerimaan jasa tunai",
			Baris: []BarisJurnal{
				{KodeAkun: "1-100", Debit: 500000},
				{KodeAkun: "4-100", Kredit: 500000},
			},
		}},
	}
}

func TestBasisValid(t *testing.T) {
	if err := basisContoh().Validate(); err != nil {
		t.Fatalf("expected valid, got %v", err)
	}
}

func TestBasisJSONRoundTrip(t *testing.T) {
	raw, err := json.Marshal(basisContoh())
	if err != nil {
		t.Fatal(err)
	}
	var got Basis
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("round trip invalid: %v", err)
	}
	if !strings.Contains(string(raw), `"kode_akun":"1-100"`) {
		t.Fatalf("unexpected json: %s", raw)
	}
}

func TestBasisInvalid(t *testing.T) {
	cases := map[string]struct {
		ubah  func(*Basis)
		pesan string
	}{
		"versi salah":      {func(b *Basis) { b.Versi = 99 }, "versi skema"},
		"akun duplikat":    {func(b *Basis) { b.Akun = append(b.Akun, b.Akun[0]) }, "duplikat"},
		"tipe tak dikenal": {func(b *Basis) { b.Akun[0].Tipe = "lain" }, "tidak dikenal"},
		"nama kosong":      {func(b *Basis) { b.Akun[0].Nama = " " }, "nama wajib"},
		"jurnal duplikat":  {func(b *Basis) { b.Jurnal = append(b.Jurnal, b.Jurnal[0]) }, "duplikat"},
		"tanggal salah":    {func(b *Basis) { b.Jurnal[0].Tanggal = "01/12/2026" }, "tanggal"},
		"satu baris":       {func(b *Basis) { b.Jurnal[0].Baris = b.Jurnal[0].Baris[:1] }, "minimal dua"},
		"tidak seimbang":   {func(b *Basis) { b.Jurnal[0].Baris[1].Kredit = 1 }, "tidak seimbang"},
		"dua sisi":         {func(b *Basis) { b.Jurnal[0].Baris[0].Kredit = 5 }, "tepat salah satu"},
		"kedua sisi nol":   {func(b *Basis) { b.Jurnal[0].Baris[0].Debit = 0 }, "tepat salah satu"},
		"negatif":          {func(b *Basis) { b.Jurnal[0].Baris[0].Debit = -1 }, "negatif"},
		"akun tak ada":     {func(b *Basis) { b.Jurnal[0].Baris[0].KodeAkun = "9-999" }, "tidak ditemukan"},

		"kode akun kosong":       {func(b *Basis) { b.Akun[0].Kode = "" }, "kode akun wajib"},
		"kode akun spasi tepi":   {func(b *Basis) { b.Akun[0].Kode = "1-100 " }, "tidak valid"},
		"kode akun kontrol":      {func(b *Basis) { b.Akun[0].Kode = "1-\x00100" }, "tidak valid"},
		"kode akun terlalu long": {func(b *Basis) { b.Akun[0].Kode = strings.Repeat("a", MaxPanjangKode+1) }, "tidak valid"},
		"kode baris spasi tepi":  {func(b *Basis) { b.Jurnal[0].Baris[0].KodeAkun = "1-100 " }, "tidak valid"},
		"kode baris kosong":      {func(b *Basis) { b.Jurnal[0].Baris[0].KodeAkun = "" }, "kode akun pada baris wajib"},
		"nama terlalu panjang":   {func(b *Basis) { b.Akun[0].Nama = strings.Repeat("n", MaxPanjangNama+1) }, "nama tidak valid"},
		"nama kontrol":           {func(b *Basis) { b.Akun[0].Nama = "Kas\n" }, "nama tidak valid"},
		"nama bidi":              {func(b *Basis) { b.Akun[0].Nama = "Kas‮" }, "nama tidak valid"},
		"nama zero-width":        {func(b *Basis) { b.Akun[0].Nama = "Ka​s" }, "nama tidak valid"},
		"keterangan bidi":        {func(b *Basis) { b.Jurnal[0].Keterangan = "a‮b" }, "keterangan tidak valid"},
		"id jurnal kosong":       {func(b *Basis) { b.Jurnal[0].ID = "" }, "id jurnal wajib"},
		"id jurnal spasi tepi":   {func(b *Basis) { b.Jurnal[0].ID = " J-001" }, "tidak valid"},
		"id jurnal terlalu long": {func(b *Basis) { b.Jurnal[0].ID = strings.Repeat("j", MaxPanjangKode+1) }, "tidak valid"},
		"keterangan panjang":     {func(b *Basis) { b.Jurnal[0].Keterangan = strings.Repeat("k", MaxPanjangKeterangan+1) }, "keterangan tidak valid"},
		"keterangan kontrol":     {func(b *Basis) { b.Jurnal[0].Keterangan = "a\x07b" }, "keterangan tidak valid"},
		"keterangan bukan utf8":  {func(b *Basis) { b.Jurnal[0].Keterangan = "\xff\xfe" }, "keterangan tidak valid"},
		"nilai melebihi batas":   {func(b *Basis) { b.Jurnal[0].Baris[0].Debit = MaxNilai + 1 }, "melebihi batas"},
		"kredit melebihi batas":  {func(b *Basis) { b.Jurnal[0].Baris[1].Kredit = MaxNilai + 1 }, "melebihi batas"},
		"terlalu banyak baris": {func(b *Basis) {
			baris := make([]BarisJurnal, MaxBarisPerJurnal+1)
			for i := range baris {
				baris[i] = BarisJurnal{KodeAkun: "1-100", Debit: 1}
			}
			b.Jurnal[0].Baris = baris
		}, "maksimal"},
		"terlalu banyak akun":   {func(b *Basis) { b.Akun = make([]Akun, MaxAkun+1) }, "jumlah akun"},
		"terlalu banyak jurnal": {func(b *Basis) { b.Jurnal = make([]Jurnal, MaxJurnal+1) }, "jumlah jurnal"},
	}
	for nama, tc := range cases {
		t.Run(nama, func(t *testing.T) {
			b := basisContoh()
			tc.ubah(&b)
			err := b.Validate()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.pesan) {
				t.Fatalf("expected error containing %q, got %q", tc.pesan, err)
			}
		})
	}
}

// Kasus luapan dari tinjauan: debit [MaxInt64, MaxInt64, 2] dan 8 kredit 2^62
// sama-sama membulat ke 0 pada int64; harus ditolak, bukan dianggap seimbang.
func TestJurnalLuapanDitolak(t *testing.T) {
	b := basisContoh()
	baris := []BarisJurnal{
		{KodeAkun: "1-100", Debit: math.MaxInt64},
		{KodeAkun: "1-100", Debit: math.MaxInt64},
		{KodeAkun: "1-100", Debit: 2},
	}
	for i := 0; i < 8; i++ {
		baris = append(baris, BarisJurnal{KodeAkun: "4-100", Kredit: 1 << 62})
	}
	b.Jurnal[0].Baris = baris
	if err := b.Validate(); err == nil {
		t.Fatal("jurnal dengan nilai meluap harus ditolak")
	}
}

// Menjaga invarian yang membuat penjumlahan tidak mungkin meluap.
func TestMaxNilaiTidakMeluap(t *testing.T) {
	if MaxNilai != 1_000_000_000_000_000 {
		t.Fatalf("MaxNilai harus 1e15, got %d", MaxNilai)
	}
	if MaxNilai > math.MaxInt64/MaxBarisPerJurnal {
		t.Fatalf("MaxNilai*MaxBarisPerJurnal melebihi MaxInt64")
	}
}

// 19 baris debit 1e18 + 1 kredit 553255926290448384 meluap menjadi seimbang
// pada int64 bila nilai per baris tidak dibatasi.
func TestJurnalLuapan19Baris(t *testing.T) {
	b := basisContoh()
	baris := make([]BarisJurnal, 0, 20)
	for i := 0; i < 19; i++ {
		baris = append(baris, BarisJurnal{KodeAkun: "1-100", Debit: 1_000_000_000_000_000_000})
	}
	baris = append(baris, BarisJurnal{KodeAkun: "4-100", Kredit: 553255926290448384})
	b.Jurnal[0].Baris = baris
	err := b.Validate()
	if err == nil || !strings.Contains(err.Error(), "melebihi batas") {
		t.Fatalf("expected 'melebihi batas', got %v", err)
	}
}

func TestBatasMaksimalDiterima(t *testing.T) {
	b := basisContoh()
	baris := make([]BarisJurnal, 0, MaxBarisPerJurnal)
	for i := 0; i < MaxBarisPerJurnal/2; i++ {
		baris = append(baris,
			BarisJurnal{KodeAkun: "1-100", Debit: MaxNilai},
			BarisJurnal{KodeAkun: "4-100", Kredit: MaxNilai})
	}
	panjang := strings.Repeat("a", MaxPanjangKode)
	b.Akun = append(b.Akun, Akun{Kode: panjang, Nama: strings.Repeat("é", MaxPanjangNama), Tipe: TipeAset})
	baris[0].KodeAkun = panjang
	b.Jurnal[0].Keterangan = strings.Repeat("k", MaxPanjangKeterangan)
	b.Jurnal[0].Baris = baris
	if err := b.Validate(); err != nil {
		t.Fatalf("batas maksimal harus diterima, got %v", err)
	}
}

func TestKeteranganKosongDiizinkan(t *testing.T) {
	b := basisContoh()
	b.Jurnal[0].Keterangan = ""
	if err := b.Validate(); err != nil {
		t.Fatalf("keterangan kosong harus diterima, got %v", err)
	}
}

func TestSaldoNormalDebit(t *testing.T) {
	debit := map[TipeAkun]bool{
		TipeAset: true, TipeBeban: true,
		TipeKewajiban: false, TipeEkuitas: false, TipePendapatan: false,
	}
	for tipe, want := range debit {
		if got := tipe.SaldoNormalDebit(); got != want {
			t.Errorf("%s: want %v, got %v", tipe, want, got)
		}
	}
}
