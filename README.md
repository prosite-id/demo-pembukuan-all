# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Panduan Pemakaian

### Prasyarat
- Go >= 1.22

### Menjalankan
```sh
go run .
```
Server mendengarkan di `:PORT` (default `8080`). Buka `http://localhost:8080/` di peramban untuk antarmuka web.

Untuk port lain:
```sh
PORT=9000 go run .
```

### Endpoint
| Metode | Path      | Keterangan                                   |
|--------|-----------|----------------------------------------------|
| GET    | `/health` | Pemeriksaan kesehatan, mengembalikan `{"ok":true}` |
| GET    | `/`       | Antarmuka web statis dari folder `public/`   |

Contoh:
```sh
curl http://localhost:8080/health
```

### Konfigurasi (environment)
| Variabel | Default | Keterangan                       |
|----------|---------|----------------------------------|
| `PORT`   | `8080`  | Port HTTP server                 |

Jangan menyimpan kredensial di kode atau di git; berkas `.env` sudah diabaikan oleh `.gitignore`.

## Serah Terima (Pengembangan)

### Struktur
- `main.go` — server HTTP dan routing (`newMux`).
- `public/` — HTML/CSS/JS statis, di-embed ke biner lewat `//go:embed public`.
- `main_test.go` — test endpoint dengan `net/http/httptest`.
- `CLAUDE.md` — konvensi repositori.

### Pemeriksaan sebelum menyerahkan perubahan
```sh
go vet ./...
go test ./...
```

### Konvensi
- Pertahankan `GET /health` mengembalikan `200 {"ok":true}`.
- Jangan menambahkan berkas biner hasil build (`preview-bin`) atau kredensial ke git.
- Jangan membuat berkas `.github/workflows/*`.

### Catatan status
Saat ini baru kerangka aplikasi: server, halaman indeks, dan `/health`. Fitur pembukuan (pencatatan transaksi dan penyimpanan data di `DATA_DIR`) belum diimplementasikan.
