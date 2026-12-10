# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## CI dan staging

- CI: `make ci` (menjalankan `go vet ./...`, `go test ./...`, dan build). Perintah yang sama didefinisikan di `.prosite/ci.json`.
- Staging: `docker build -t pembukuan-staging .`, lalu `docker run -p 8080:8080 --env-file .env pembukuan-staging`. Salin `.env.example` ke `.env`; verifikasi dengan `GET /health`.
- `.github/workflows/*` sengaja tidak dipakai (GitHub App tidak memiliki izin `workflows`).
