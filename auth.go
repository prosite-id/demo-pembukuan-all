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

	maxFailures   = 5
	failureWindow = time.Minute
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

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
}

// blocked melaporkan apakah ip sudah mencapai batas gagal, beserta sisa waktu tunggu.
func (a *authHandler) blocked(ip string) (bool, time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.sweep(now)
	rec, ok := a.failures[ip]
	if ok && rec.count >= maxFailures {
		return true, rec.reset.Sub(now)
	}
	return false, 0
}

func (a *authHandler) recordFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	rec, ok := a.failures[ip]
	if !ok || !now.Before(rec.reset) {
		rec = failureRecord{reset: now.Add(failureWindow)}
	}
	rec.count++
	a.failures[ip] = rec
}

func (a *authHandler) clearFailures(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, ip)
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

	ip := clientIP(r)
	if limited, wait := a.blocked(ip); limited {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeJSON(w, http.StatusTooManyRequests, `{"ok":false,"error":"terlalu banyak percobaan, coba lagi nanti"}`)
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

	userOK := equalHashed(req.Username, wantUser)
	passOK := equalHashed(req.Password, wantPass)
	if !userOK || !passOK {
		a.recordFailure(ip)
		writeJSON(w, http.StatusUnauthorized, `{"ok":false,"error":"username atau password salah"}`)
		return
	}
	a.clearFailures(ip)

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
