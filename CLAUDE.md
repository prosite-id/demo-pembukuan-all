# Website Pembukuan (Golang)

## Tech Stack
- Bahasa: Go (>= 1.22)
- HTTP Server & API: standard library `net/http` (`http.NewServeMux`)
- Frontend Web: HTML/CSS/JS statis di folder `public/` yang di-embed (`//go:embed public`) dan dilayani oleh server Go
- Penyimpanan data: file JSON lokal di `DATA_DIR` (fallback `/tmp/pembukuan-data` atau memori bila filesystem read-only)
- Testing: `go test ./...` (`net/http/httptest`)
- Static check: `go vet ./...`

## Konvensi
- Port diambil dari env `PORT` (default `8080`), bind ke `:PORT`
- Pertahankan endpoint `GET /health` mengembalikan `200 {"ok":true}`
- Jangan tulis file biner hasil build (`preview-bin`) atau kredensial ke git
- Jangan membuat file `.github/workflows/*` (ditolak GitHub App tanpa izin `workflows`)
