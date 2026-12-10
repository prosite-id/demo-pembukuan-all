package main

import (
	"encoding/json"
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
