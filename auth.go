package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	sessionCookie      = "pembukuan_session"
	sessionTTL         = 24 * time.Hour
	maxSessionsPerUser = 5
	minPasswordLen     = 8
	maxPasswordLen     = 128
	maxNamaRunes       = 100
	maxEmailLen        = 254
	maxBodyBytes       = 16 << 10

	loginIPLimit        = 30  // percobaan login per IP per menit
	loginFailLimit      = 5   // percobaan login per email per 15 menit (direset saat berhasil)
	registerLimit       = 10  // pendaftaran per IP per jam
	registerGlobalLimit = 100 // pendaftaran seluruh IP per jam
	maxUsers            = 10000
	maxLimiterKeys      = 10000 // batas kunci per limiter; kunci baru ditolak bila penuh
	hashWaitDefault     = 5 * time.Second
)

// pbkdf2Iterations dapat diturunkan di test agar cepat; nilainya disimpan di dalam hash.
var pbkdf2Iterations = 210000

type userRec struct {
	Email        string    `json:"email"`
	Nama         string    `json:"nama"`
	PasswordHash string    `json:"password_hash"`
	CreatedAt    time.Time `json:"created_at"`
}

type sessionRec struct {
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

type authData struct {
	Users    map[string]userRec    `json:"users"`    // kunci: email (huruf kecil)
	Sessions map[string]sessionRec `json:"sessions"` // kunci: sha256 token sesi
}

// rateLimiter menghitung kejadian per kunci dalam jendela waktu geser.
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	maxKeys int
	hits    map[string][]time.Time
	now     func() time.Time
	swept   time.Time
}

func newRateLimiter(limit int, window time.Duration, now func() time.Time) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, maxKeys: maxLimiterKeys, hits: map[string][]time.Time{}, now: now}
}

func (l *rateLimiter) pruneLocked(key string) []time.Time {
	now := l.now()
	// bila map penuh, bersihkan kunci kedaluwarsa paling sering sekali per detik
	if len(l.hits) >= l.maxKeys && now.Sub(l.swept) >= time.Second {
		l.swept = now
		for k := range l.hits {
			l.pruneKeyLocked(k, now)
		}
	}
	return l.pruneKeyLocked(key, now)
}

func (l *rateLimiter) pruneKeyLocked(key string, now time.Time) []time.Time {
	h := l.hits[key]
	i := 0
	for i < len(h) && !h[i].After(now.Add(-l.window)) {
		i++
	}
	h = h[i:]
	if len(h) == 0 {
		delete(l.hits, key)
		return nil
	}
	l.hits[key] = h
	return h
}

// allow mencatat satu kejadian secara atomik; false bila batas sudah tercapai atau
// map penuh dan kunci belum dikenal (gagal tertutup).
func (l *rateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	h := l.pruneLocked(key)
	if len(h) >= l.limit {
		return false
	}
	if h == nil && len(l.hits) >= l.maxKeys {
		return false
	}
	l.hits[key] = append(h, l.now())
	return true
}

func (l *rateLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// authService menyimpan pengguna dan sesi; bila path kosong hanya di memori.
type authService struct {
	mu   sync.Mutex
	path string
	data authData
	now  func() time.Time

	loginIP     *rateLimiter
	loginFail   *rateLimiter
	registerIP  *rateLimiter
	registerAll *rateLimiter // semua IP; kunci tunggal

	maxUsers int

	hashSem  chan struct{} // membatasi hashing PBKDF2 yang berjalan bersamaan
	hashWait time.Duration

	secureCookie bool // paksa atribut Secure pada cookie (COOKIE_SECURE)
	trustProxy   bool // percaya X-Forwarded-For dari proxy (TRUST_PROXY)
}

func newMemoryAuthService() *authService {
	s := &authService{now: time.Now, hashWait: hashWaitDefault, maxUsers: maxUsers}
	s.data = authData{Users: map[string]userRec{}, Sessions: map[string]sessionRec{}}
	now := func() time.Time { return s.now() }
	s.loginIP = newRateLimiter(loginIPLimit, time.Minute, now)
	s.loginFail = newRateLimiter(loginFailLimit, 15*time.Minute, now)
	s.registerIP = newRateLimiter(registerLimit, time.Hour, now)
	s.registerAll = newRateLimiter(registerGlobalLimit, time.Hour, now)
	s.hashSem = make(chan struct{}, runtime.NumCPU())
	return s
}

// newAuthService memuat path. Berkas yang tidak bisa dibaca menghasilkan error; berkas yang
// isinya rusak dipindahkan ke <path>.corrupt-<waktu> agar tidak tertimpa, lalu mulai kosong.
func newAuthService(path string) (*authService, error) {
	s := newMemoryAuthService()
	s.path = path
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("auth: membaca %s: %w", path, err)
	}
	var d authData
	if err := json.Unmarshal(b, &d); err != nil {
		backup := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
		if rerr := os.Rename(path, backup); rerr != nil {
			return nil, fmt.Errorf("auth: %s rusak (%v) dan gagal dicadangkan: %w", path, err, rerr)
		}
		log.Printf("auth: %s rusak (%v); dicadangkan ke %s, memulai data kosong", path, err, backup)
		return s, nil
	}
	if d.Users != nil {
		s.data.Users = d.Users
	}
	if d.Sessions != nil {
		s.data.Sessions = d.Sessions
	}
	return s, nil
}

// ensureDir membuat dir; bila strict, dir harus nyata (bukan symlink) dan privat milik proses ini.
func ensureDir(dir string, strict bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !strict {
		return nil
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s bukan direktori", dir)
	}
	// chmod gagal bila direktori bukan milik kita (mis. dibuat pengguna lain di /tmp)
	return os.Chmod(dir, 0o700)
}

// openAuthService memakai dir, lalu /tmp/pembukuan-data, lalu memori bila tidak bisa ditulis.
// Error dikembalikan bila berkas data ada tetapi tidak bisa dibaca atau dicadangkan.
func openAuthService(dir string) (*authService, error) {
	candidates := []struct {
		dir    string
		strict bool
	}{{dir, false}, {filepath.Join(os.TempDir(), "pembukuan-data"), true}}
	for _, c := range candidates {
		if c.dir == "" {
			continue
		}
		if err := ensureDir(c.dir, c.strict); err != nil {
			log.Printf("auth: direktori %s tidak dipakai: %v", c.dir, err)
			continue
		}
		s, err := newAuthService(filepath.Join(c.dir, "auth.json"))
		if err != nil {
			return nil, err
		}
		if err := s.persistLocked(); err != nil {
			log.Printf("auth: direktori %s tidak bisa ditulis: %v", c.dir, err)
			continue
		}
		log.Printf("auth: data disimpan di %s", s.path)
		return s, nil
	}
	log.Printf("auth: tidak ada direktori yang bisa ditulis, memakai penyimpanan memori (data hilang saat restart)")
	return newMemoryAuthService(), nil
}

// configureFromEnv membaca COOKIE_SECURE dan TRUST_PROXY.
func (s *authService) configureFromEnv() {
	s.secureCookie = os.Getenv("COOKIE_SECURE") == "true"
	s.trustProxy = os.Getenv("TRUST_PROXY") == "true"
}

func (s *authService) persistLocked() error {
	if s.path == "" {
		return nil
	}
	b, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	// fsync sebelum rename agar mesin mati mendadak tidak meninggalkan auth.json kosong
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(s.path)); err == nil { // best-effort: sinkronkan entri direktori
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	dk := make([]byte, 0, blocks*hLen)
	u := make([]byte, 0, hLen)
	for b := 1; b <= blocks; b++ {
		prf.Reset()
		prf.Write(salt)
		prf.Write([]byte{byte(b >> 24), byte(b >> 16), byte(b >> 8), byte(b)})
		dk = prf.Sum(dk)
		t := dk[len(dk)-hLen:]
		u = append(u[:0], t...)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
	}
	return dk[:keyLen]
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// burnPassword menyamakan waktu respons login untuk email yang tidak terdaftar.
func burnPassword(password string) {
	dummyOnce.Do(func() { dummyHash, _ = hashPassword("dummy-password") })
	verifyPassword(password, dummyHash)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

var (
	errEmailTaken = errors.New("email sudah terdaftar")
	errBadLogin   = errors.New("email atau kata sandi salah")
	errBusy       = errors.New("server sedang sibuk, coba lagi")
	errStore      = errors.New("gagal menyimpan data")
)

// withHashSlot menjalankan fn (hashing PBKDF2) setelah mendapat slot dari semaphore.
func (s *authService) withHashSlot(ctx context.Context, fn func()) error {
	t := time.NewTimer(s.hashWait)
	defer t.Stop()
	select {
	case s.hashSem <- struct{}{}:
	case <-ctx.Done():
		return errBusy
	case <-t.C:
		return errBusy
	}
	defer func() { <-s.hashSem }()
	fn()
	return nil
}

func (s *authService) register(ctx context.Context, email, nama, password string) (userRec, error) {
	s.mu.Lock()
	_, taken := s.data.Users[email]
	s.mu.Unlock()
	if taken { // cek murah sebelum hashing
		return userRec{}, errEmailTaken
	}
	var hash string
	var herr error
	if err := s.withHashSlot(ctx, func() { hash, herr = hashPassword(password) }); err != nil {
		return userRec{}, err
	}
	if herr != nil {
		return userRec{}, herr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Users[email]; ok {
		return userRec{}, errEmailTaken
	}
	if len(s.data.Users) >= s.maxUsers {
		return userRec{}, errBusy
	}
	u := userRec{Email: email, Nama: nama, PasswordHash: hash, CreatedAt: s.now().UTC()}
	s.data.Users[email] = u
	if err := s.persistLocked(); err != nil {
		delete(s.data.Users, email)
		log.Printf("auth: gagal menyimpan pengguna baru: %v", err)
		return userRec{}, errStore
	}
	return u, nil
}

// login memverifikasi kredensial dan mengembalikan token sesi mentah (hanya hash-nya yang disimpan).
func (s *authService) login(ctx context.Context, email, password string) (string, userRec, error) {
	s.mu.Lock()
	u, ok := s.data.Users[email]
	s.mu.Unlock()
	good := false
	if err := s.withHashSlot(ctx, func() {
		if ok {
			good = verifyPassword(password, u.PasswordHash)
		} else {
			burnPassword(password)
		}
	}); err != nil {
		return "", userRec{}, err
	}
	if !good {
		return "", userRec{}, errBadLogin
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", userRec{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)

	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.data.Sessions
	next := make(map[string]sessionRec, len(old)+1)
	now := s.now()
	for k, v := range old {
		if v.ExpiresAt.After(now) {
			next[k] = v
		}
	}
	for {
		count, oldestKey := 0, ""
		for k, v := range next {
			if v.Email != email {
				continue
			}
			count++
			if oldestKey == "" || v.ExpiresAt.Before(next[oldestKey].ExpiresAt) {
				oldestKey = k
			}
		}
		if count < maxSessionsPerUser {
			break
		}
		delete(next, oldestKey)
	}
	next[hashToken(token)] = sessionRec{Email: email, ExpiresAt: now.Add(sessionTTL)}
	s.data.Sessions = next
	if err := s.persistLocked(); err != nil {
		s.data.Sessions = old
		log.Printf("auth: gagal menyimpan sesi: %v", err)
		return "", userRec{}, errStore
	}
	return token, u, nil
}

func (s *authService) lookup(token string) (userRec, bool) {
	if token == "" {
		return userRec{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hashToken(token)
	sess, ok := s.data.Sessions[key]
	if !ok {
		return userRec{}, false
	}
	if !sess.ExpiresAt.After(s.now()) {
		delete(s.data.Sessions, key)
		_ = s.persistLocked()
		return userRec{}, false
	}
	u, ok := s.data.Users[sess.Email]
	return u, ok
}

func (s *authService) logout(token string) error {
	if token == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hashToken(token)
	sess, ok := s.data.Sessions[key]
	if !ok {
		return nil
	}
	delete(s.data.Sessions, key)
	if err := s.persistLocked(); err != nil {
		s.data.Sessions[key] = sess
		log.Printf("auth: gagal menyimpan logout: %v", err)
		return errStore
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func publicUser(u userRec) map[string]string {
	return map[string]string{"email": u.Email, "nama": u.Nama}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		// tidak boleh ada data sisa setelah objek JSON
		if _, derr := dec.Token(); derr != io.EOF {
			err = errors.New("data sisa")
		}
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "body terlalu besar")
			return false
		}
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return false
	}
	return true
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > maxEmailLen {
		return "", false
	}
	return email, true
}

func validNama(nama string) bool {
	if utf8.RuneCountInString(nama) > maxNamaRunes || !utf8.ValidString(nama) {
		return false
	}
	for _, r := range nama {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// limiterKey menyeragamkan IP; IPv6 dikelompokkan per /64 agar rotasi alamat dalam satu
// prefiks tidak melewati batas.
func limiterKey(ip net.IP) string {
	if ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return ip.String()
}

func (s *authService) clientIP(r *http.Request) string {
	if s.trustProxy {
		// entri paling kanan ditambahkan oleh proxy tepercaya; sisanya bisa dipalsukan klien
		parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			return limiterKey(ip)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil {
		return limiterKey(ip)
	}
	return host
}

func (s *authService) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	secure := s.secureCookie || r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func tooManyRequests(w http.ResponseWriter, window time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
	writeError(w, http.StatusTooManyRequests, "terlalu banyak percobaan, coba lagi nanti")
}

func (s *authService) writeServiceError(w http.ResponseWriter, err error) {
	if errors.Is(err, errBusy) {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeError(w, http.StatusInternalServerError, "terjadi kesalahan")
}

func (s *authService) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/register", func(w http.ResponseWriter, r *http.Request) {
		if !s.registerIP.allow(s.clientIP(r)) || !s.registerAll.allow("*") {
			tooManyRequests(w, s.registerIP.window)
			return
		}
		var in struct {
			Email    string `json:"email"`
			Nama     string `json:"nama"`
			Password string `json:"password"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		email, ok := normalizeEmail(in.Email)
		if !ok {
			writeError(w, http.StatusBadRequest, "email tidak valid")
			return
		}
		nama := strings.TrimSpace(in.Nama)
		if !validNama(nama) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("nama maksimal %d karakter dan tanpa karakter kontrol", maxNamaRunes))
			return
		}
		if n := utf8.RuneCountInString(in.Password); n < minPasswordLen || n > maxPasswordLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("kata sandi harus %d-%d karakter", minPasswordLen, maxPasswordLen))
			return
		}
		u, err := s.register(r.Context(), email, nama, in.Password)
		// 409 membuka keberadaan akun (termasuk lewat waktu respons); risiko ini diterima demi
		// umpan balik yang jelas dan dibatasi oleh rate limit register
		if errors.Is(err, errEmailTaken) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			s.writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, publicUser(u))
	})

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		if !s.loginIP.allow(s.clientIP(r)) {
			tooManyRequests(w, s.loginIP.window)
			return
		}
		var in struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		email := strings.ToLower(strings.TrimSpace(in.Email))
		if len(email) > maxEmailLen || utf8.RuneCountInString(in.Password) > maxPasswordLen {
			writeError(w, http.StatusUnauthorized, errBadLogin.Error())
			return
		}
		// slot per email dipesan secara atomik sebelum hashing, sehingga permintaan serentak
		// tidak bisa melampaui batas; slot dikembalikan (reset) saat login berhasil
		if !s.loginFail.allow(email) {
			tooManyRequests(w, s.loginFail.window)
			return
		}
		token, u, err := s.login(r.Context(), email, in.Password)
		if errors.Is(err, errBadLogin) {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if err != nil {
			s.writeServiceError(w, err)
			return
		}
		s.loginFail.reset(email)
		s.setSessionCookie(w, r, token, int(sessionTTL.Seconds()))
		writeJSON(w, http.StatusOK, publicUser(u))
	})

	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if err := s.logout(sessionToken(r)); err != nil {
			s.writeServiceError(w, err)
			return
		}
		s.setSessionCookie(w, r, "", -1)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.lookup(sessionToken(r))
		if !ok {
			writeError(w, http.StatusUnauthorized, "belum masuk")
			return
		}
		writeJSON(w, http.StatusOK, publicUser(u))
	})
}
