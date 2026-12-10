# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Rilis produksi

Variabel environment didokumentasikan di `.env.example` (`PORT`, `DATA_DIR`).

```
docker build -t pembukuan .
docker run -p 8080:8080 -e PORT=8080 -v pembukuan-data:/data -e DATA_DIR=/data pembukuan
```

- Health check: `GET /health` → `200 {"ok":true}`.
- Server menangani `SIGTERM`/`SIGINT` dengan graceful shutdown (10 detik).
