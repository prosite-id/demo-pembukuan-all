package main

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() { pbkdf2Iterations = 1000 }

func post(h http.Handler, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func me(h http.Handler, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func sessionCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatal("cookie sesi tidak ada")
	return nil
}

const regBody = `{"email":"Budi@Example.com","nama":"Budi","password":"rahasia123"}`

func TestPBKDF2Vectors(t *testing.T) {
	got := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), 4096, 32))
	want := "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestRegisterLoginMeLogout(t *testing.T) {
	h := newMux()

	rec := post(h, "/api/auth/register", regBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "password") || !strings.Contains(rec.Body.String(), "budi@example.com") {
		t.Fatalf("body register tidak sesuai: %s", rec.Body.String())
	}

	if rec := me(h); rec.Code != http.StatusUnauthorized {
		t.Fatalf("me tanpa sesi: %d", rec.Code)
	}

	rec = post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	c := sessionCookieOf(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Value == "" {
		t.Fatalf("atribut cookie salah: %+v", c)
	}

	rec = me(h, c)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"nama":"Budi"`) {
		t.Fatalf("me: %d %s", rec.Code, rec.Body.String())
	}

	rec = post(h, "/api/auth/logout", `{}`, c)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := me(h, c); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sesi masih berlaku setelah logout: %d", rec.Code)
	}
}

func TestRegisterValidation(t *testing.T) {
	h := newMux()
	if rec := post(h, "/api/auth/register", regBody); rec.Code != http.StatusCreated {
		t.Fatalf("register: %d", rec.Code)
	}
	cases := []struct {
		name, body string
		want       int
	}{
		{"duplikat beda huruf", `{"email":"BUDI@example.com","password":"rahasia123"}`, http.StatusConflict},
		{"email salah", `{"email":"bukan-email","password":"rahasia123"}`, http.StatusBadRequest},
		{"email dengan nama", `{"email":"Budi <b@example.com>","password":"rahasia123"}`, http.StatusBadRequest},
		{"sandi pendek", `{"email":"a@example.com","password":"short"}`, http.StatusBadRequest},
		{"sandi terlalu panjang", `{"email":"a@example.com","password":"` + strings.Repeat("x", 129) + `"}`, http.StatusBadRequest},
		{"json rusak", `{`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		if rec := post(h, "/api/auth/register", tc.body); rec.Code != tc.want {
			t.Errorf("%s: want %d got %d", tc.name, tc.want, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(regBody))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("content-type salah: %d", rec.Code)
	}
}

func TestLoginRejectsBadCredentials(t *testing.T) {
	h := newMux()
	post(h, "/api/auth/register", regBody)
	for _, body := range []string{
		`{"email":"budi@example.com","password":"salah-salah"}`,
		`{"email":"tidak@ada.com","password":"rahasia123"}`,
	} {
		rec := post(h, "/api/auth/login", body)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", body, rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("cookie tidak boleh diset saat gagal")
		}
	}
}

func TestSessionExpires(t *testing.T) {
	a := newAuthService("")
	now := time.Now()
	a.now = func() time.Time { return now }
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)
	c := sessionCookieOf(t, post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`))

	if rec := me(h, c); rec.Code != http.StatusOK {
		t.Fatalf("me: %d", rec.Code)
	}
	now = now.Add(sessionTTL + time.Minute)
	if rec := me(h, c); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sesi kedaluwarsa masih diterima: %d", rec.Code)
	}
}

func TestSecureCookieBehindHTTPSProxy(t *testing.T) {
	h := newMux()
	post(h, "/api/auth/register", regBody)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"email":"budi@example.com","password":"rahasia123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if c := sessionCookieOf(t, rec); !c.Secure {
		t.Fatal("cookie harus Secure di balik HTTPS")
	}
}

func TestPersistenceAndTokenHashed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	a := newAuthService(path)
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)
	c := sessionCookieOf(t, post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`))

	h2 := newMuxWith(newAuthService(path))
	if rec := me(h2, c); rec.Code != http.StatusOK {
		t.Fatalf("sesi tidak bertahan setelah restart: %d", rec.Code)
	}
	if _, ok := a.data.Sessions[c.Value]; ok {
		t.Fatal("token mentah tidak boleh menjadi kunci penyimpanan")
	}
	if strings.Contains(a.data.Users["budi@example.com"].PasswordHash, "rahasia123") {
		t.Fatal("kata sandi tersimpan polos")
	}
}

func TestOpenAuthServiceFallsBackToMemory(t *testing.T) {
	// path di bawah berkas biasa tidak bisa dibuat sebagai direktori
	f := filepath.Join(t.TempDir(), "berkas")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", filepath.Join(f, "x"))
	if s := openAuthService(filepath.Join(f, "data")); s.path != "" {
		t.Fatalf("seharusnya memori, path=%q", s.path)
	}
}
