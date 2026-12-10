# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Rilis produksi

Variabel environment didokumentasikan di `.env.example` (`PORT`, `DATA_DIR`).

```
docker build -t pembukuan .
docker run -p 8080:8080 -e PORT=8080 pembukuan
```

`DATA_DIR` belum dibaca oleh kode. Saat penyimpanan data ditambahkan, siapkan
direktori yang bisa ditulis UID 65532 (image berjalan sebagai nonroot).

- Health check: `GET /health` → `200 {"ok":true}`.
- Server menangani `SIGTERM`/`SIGINT` dengan graceful shutdown (10 detik).
