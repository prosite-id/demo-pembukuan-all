# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Daftar Transaksi (T-142)

- Halaman: `/transaksi.html`. API: `GET /api/transactions?jenis=&q=&limit=&offset=` dan `POST /api/transactions` (`Content-Type: application/json`).
- Data disimpan di `DATA_DIR/transactions.json` (default `data/`). Bila file rusak/tidak valid, API menjawab 503 dan file tidak ditimpa; perbaiki atau pindahkan file itu secara manual.
- Batas: jumlah 1–100.000.000.000, keterangan ≤ 200 karakter, maksimal 10.000 transaksi, `limit` ≤ 200 (default 50).

**Keputusan: autentikasi ditunda.** Belum ada konsep pengguna/organisasi, sehingga API transaksi terbuka bagi siapa pun yang dapat mengaksesnya. Jangan buka preview/deploy ke publik sebelum autentikasi dan pembatasan per organisasi ditambahkan (tugas terpisah).
