# Website Pembukuan — PT. Gotong Royong

Aplikasi pembukuan berbasis Go (`net/http`) dan antarmuka web statis.

## Login

Kredensial dibaca dari env `AUTH_USERNAME` dan `AUTH_PASSWORD` (lihat `.env.example`).
`POST /api/login` dibatasi 5 percobaan per klien dan 50 percobaan global per menit (balasan 429).
Klien dikenali dari `RemoteAddr` (IPv6 dikelompokkan per /64), bukan `X-Forwarded-For`; di belakang
reverse proxy semua klien tampak satu alamat, sehingga batas per klien menjadi batas bersama.
