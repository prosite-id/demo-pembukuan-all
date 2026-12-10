package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "session"
	sessionTTL    = 12 * time.Hour

	// Batas percobaan login per klien dan global (satu akun bersama), per jendela.
	maxFailures       = 5
	maxGlobalFailures = 50
	failureWindow     = time.Minute
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type failureRecord struct {
	count int
	reset time.Time
}

// authHandler memvalidasi kredensial terhadap AUTH_USERNAME/AUTH_PASSWORD,
// membatasi percobaan gagal per IP, dan menyimpan sesi (dengan TTL) di memori.
type authHandler struct {
	mu       sync.Mutex
	now      func() time.Time
	sessions map[string]time.Time
	failures map[string]failureRecord
	global   failureRecord
}

func newAuthHandler() *authHandler {
	return &authHandler{
		now:      time.Now,
		sessions: map[string]time.Time{},
		failures: map[string]failureRecord{},
	}
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// clientIP mengembalikan kunci pembatasan untuk klien: alamat IPv4, atau prefiks /64 untuk
// IPv6 agar satu penyerang tidak mendapat jatah baru per alamat. Memakai RemoteAddr, bukan
// X-Forwarded-For; di belakang reverse proxy semua klien tampak satu alamat, dan batas
// per klien praktis menjadi batas bersama.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return host
	}
	if ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

// sweep menghapus sesi dan catatan gagal yang sudah kedaluwarsa. Pemanggil harus memegang mu.
func (a *authHandler) sweep(now time.Time) {
	for token, exp := range a.sessions {
		if !now.Before(exp) {
			delete(a.sessions, token)
		}
	}
	for ip, rec := range a.failures {
		if !now.Before(rec.reset) {
			delete(a.failures, ip)
		}
	}
	if !now.Before(a.global.reset) {
		a.global = failureRecord{}
	}
}

// reserve memeriksa batas dan memesan satu slot percobaan untuk ip dalam satu langkah di bawah
// satu kunci, sehingga permintaan serentak tidak bisa sama-sama lolos pengecekan. Bila ditolak,
// wait adalah sisa waktu tunggu. Slot dikembalikan lewat refund bila login berhasil.
func (a *authHandler) reserve(ip string) (ok bool, wait time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.sweep(now)

	rec := a.failures[ip]
	if rec.count >= maxFailures {
		return false, rec.reset.Sub(now)
	}
	if a.global.count >= maxGlobalFailures {
		return false, a.global.reset.Sub(now)
	}
	if rec.count == 0 {
		rec.reset = now.Add(failureWindow)
	}
	rec.count++
	a.failures[ip] = rec
	if a.global.count == 0 {
		a.global.reset = now.Add(failureWindow)
	}
	a.global.count++
	return true, 0
}

// refund mengembalikan slot yang dipesan reserve untuk login yang berhasil.
func (a *authHandler) refund(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if rec, ok := a.failures[ip]; ok {
		if rec.count--; rec.count <= 0 {
			delete(a.failures, ip)
		} else {
			a.failures[ip] = rec
		}
	}
	if a.global.count > 0 {
		a.global.count--
	}
}

// valid melaporkan apakah token adalah sesi yang masih berlaku.
func (a *authHandler) valid(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[token]
	return ok && a.now().Before(exp)
}

// equalHashed membandingkan SHA-256 kedua nilai agar waktu respons tidak membocorkan panjang.
func equalHashed(got, want string) bool {
	g := sha256.Sum256([]byte(got))
	w := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(g[:], w[:]) == 1
}

func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (a *authHandler) login(w http.ResponseWriter, r *http.Request) {
	wantUser := os.Getenv("AUTH_USERNAME")
	wantPass := os.Getenv("AUTH_PASSWORD")
	if wantUser == "" || wantPass == "" {
		writeJSON(w, http.StatusServiceUnavailable, `{"ok":false,"error":"login belum dikonfigurasi"}`)
		return
	}

	if !isJSON(r) {
		writeJSON(w, http.StatusUnsupportedMediaType, `{"ok":false,"error":"Content-Type harus application/json"}`)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, `{"ok":false,"error":"permintaan tidak valid"}`)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, `{"ok":false,"error":"username dan password wajib diisi"}`)
		return
	}

	// Pengecekan batas dan pemesanan slot atomik, tepat sebelum kredensial dibandingkan.
	ip := clientIP(r)
	ok, wait := a.reserve(ip)
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeJSON(w, http.StatusTooManyRequests, `{"ok":false,"error":"terlalu banyak percobaan, coba lagi nanti"}`)
		return
	}

	userOK := equalHashed(req.Username, wantUser)
	passOK := equalHashed(req.Password, wantPass)
	if !userOK || !passOK {
		writeJSON(w, http.StatusUnauthorized, `{"ok":false,"error":"username atau password salah"}`)
		return
	}
	a.refund(ip)

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		writeJSON(w, http.StatusInternalServerError, `{"ok":false,"error":"gagal membuat sesi"}`)
		return
	}
	token := hex.EncodeToString(buf)
	a.mu.Lock()
	now := a.now()
	a.sweep(now)
	a.sessions[token] = now.Add(sessionTTL)
	a.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureRequest(r),
	})
	writeJSON(w, http.StatusOK, `{"ok":true}`)
}

// logout menghapus sesi milik cookie (bila ada) dan mengosongkan cookie.
func (a *authHandler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		delete(a.sessions, c.Value)
		a.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secureRequest(r),
	})
	writeJSON(w, http.StatusOK, `{"ok":true}`)
}
