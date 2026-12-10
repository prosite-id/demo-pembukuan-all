package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie  = "pembukuan_session"
	sessionTTL     = 24 * time.Hour
	minPasswordLen = 8
	maxPasswordLen = 128
	maxBodyBytes   = 16 << 10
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

// authService menyimpan pengguna dan sesi; bila path kosong hanya di memori.
type authService struct {
	mu   sync.Mutex
	path string
	data authData
	now  func() time.Time
}

// openAuthService memakai dir, lalu /tmp/pembukuan-data, lalu memori bila tidak bisa ditulis.
func openAuthService(dir string) *authService {
	for _, d := range []string{dir, filepath.Join(os.TempDir(), "pembukuan-data")} {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			continue
		}
		s := newAuthService(filepath.Join(d, "auth.json"))
		if err := s.persistLocked(); err != nil {
			continue
		}
		return s
	}
	log.Printf("auth: DATA_DIR tidak bisa ditulis, memakai penyimpanan memori")
	return newAuthService("")
}

func newAuthService(path string) *authService {
	s := &authService{path: path, now: time.Now}
	s.data = authData{Users: map[string]userRec{}, Sessions: map[string]sessionRec{}}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var d authData
			if json.Unmarshal(b, &d) == nil {
				s.data = d
			}
		}
		if s.data.Users == nil {
			s.data.Users = map[string]userRec{}
		}
		if s.data.Sessions == nil {
			s.data.Sessions = map[string]sessionRec{}
		}
	}
	return s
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
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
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
)

func (s *authService) register(email, nama, password string) (userRec, error) {
	hash, err := hashPassword(password)
	if err != nil {
		return userRec{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Users[email]; ok {
		return userRec{}, errEmailTaken
	}
	u := userRec{Email: email, Nama: nama, PasswordHash: hash, CreatedAt: s.now().UTC()}
	s.data.Users[email] = u
	if err := s.persistLocked(); err != nil {
		log.Printf("auth: gagal menyimpan: %v", err)
	}
	return u, nil
}

// login memverifikasi kredensial dan mengembalikan token sesi mentah (hanya hash-nya yang disimpan).
func (s *authService) login(email, password string) (string, userRec, error) {
	s.mu.Lock()
	u, ok := s.data.Users[email]
	s.mu.Unlock()
	if !ok {
		burnPassword(password)
		return "", userRec{}, errBadLogin
	}
	if !verifyPassword(password, u.PasswordHash) {
		return "", userRec{}, errBadLogin
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", userRec{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.data.Sessions[hashToken(token)] = sessionRec{Email: email, ExpiresAt: s.now().Add(sessionTTL)}
	if err := s.persistLocked(); err != nil {
		log.Printf("auth: gagal menyimpan: %v", err)
	}
	return token, u, nil
}

func (s *authService) pruneLocked() {
	now := s.now()
	for k, v := range s.data.Sessions {
		if !v.ExpiresAt.After(now) {
			delete(s.data.Sessions, k)
		}
	}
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

func (s *authService) logout(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hashToken(token)
	if _, ok := s.data.Sessions[key]; ok {
		delete(s.data.Sessions, key)
		if err := s.persistLocked(); err != nil {
			log.Printf("auth: gagal menyimpan: %v", err)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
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
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "body JSON tidak valid")
		return false
	}
	return true
}

func normalizeEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", false
	}
	return email, true
}

func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *authService) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/register", func(w http.ResponseWriter, r *http.Request) {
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
		if len(nama) > 100 {
			writeError(w, http.StatusBadRequest, "nama maksimal 100 karakter")
			return
		}
		if len(in.Password) < minPasswordLen || len(in.Password) > maxPasswordLen {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("kata sandi harus %d-%d karakter", minPasswordLen, maxPasswordLen))
			return
		}
		u, err := s.register(email, nama, in.Password)
		if errors.Is(err, errEmailTaken) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "terjadi kesalahan")
			return
		}
		writeJSON(w, http.StatusCreated, publicUser(u))
	})

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if !decodeJSON(w, r, &in) {
			return
		}
		email := strings.ToLower(strings.TrimSpace(in.Email))
		if len(in.Password) > maxPasswordLen {
			writeError(w, http.StatusUnauthorized, errBadLogin.Error())
			return
		}
		token, u, err := s.login(email, in.Password)
		if errors.Is(err, errBadLogin) {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "terjadi kesalahan")
			return
		}
		setSessionCookie(w, r, token, int(sessionTTL.Seconds()))
		writeJSON(w, http.StatusOK, publicUser(u))
	})

	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		s.logout(sessionToken(r))
		setSessionCookie(w, r, "", -1)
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
