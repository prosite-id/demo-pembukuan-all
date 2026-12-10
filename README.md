# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Menjalankan

```
go run .          # server di :8080 (ubah dengan env PORT)
go test ./...
go vet ./...
```

Lihat `.env.example` untuk daftar variabel environment. Endpoint `GET /health` mengembalikan `{"ok":true}`.
