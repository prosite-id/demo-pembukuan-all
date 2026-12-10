package main

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	a := newMemoryAuthService()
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
	a, err := newAuthService(path)
	if err != nil {
		t.Fatal(err)
	}
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)
	c := sessionCookieOf(t, post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`))

	a2, err := newAuthService(path)
	if err != nil {
		t.Fatal(err)
	}
	h2 := newMuxWith(a2)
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
	s, err := openAuthService(filepath.Join(f, "data"))
	if err != nil || s.path != "" {
		t.Fatalf("seharusnya memori, path=%q err=%v", s.path, err)
	}
}

func TestOpenAuthServiceRejectsSymlinkedFallbackDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if err := os.Symlink(t.TempDir(), filepath.Join(tmp, "pembukuan-data")); err != nil {
		t.Skip("symlink tidak didukung:", err)
	}
	s, err := openAuthService("")
	if err != nil || s.path != "" {
		t.Fatalf("symlink harus ditolak, path=%q err=%v", s.path, err)
	}
}

func TestCorruptAuthFileIsBackedUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, []byte("{rusak"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := openAuthService(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.data.Users) != 0 {
		t.Fatal("data seharusnya kosong")
	}
	backups, _ := filepath.Glob(path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("berkas rusak harus dicadangkan, ditemukan %v", backups)
	}
	if b, _ := os.ReadFile(backups[0]); string(b) != "{rusak" {
		t.Fatalf("isi cadangan berubah: %q", b)
	}
}

func TestUnreadableAuthFileIsError(t *testing.T) {
	dir := t.TempDir()
	// auth.json berupa direktori: ReadFile gagal dengan error selain "tidak ada"
	if err := os.Mkdir(filepath.Join(dir, "auth.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := openAuthService(dir); err == nil {
		t.Fatal("seharusnya error, bukan menimpa berkas")
	}
}

// storeFailure membuat penyimpanan gagal menulis: path.tmp dijadikan direktori.
func storeFailure(t *testing.T) *authService {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	a, err := newAuthService(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRegisterFailsAndRollsBackWhenStoreFails(t *testing.T) {
	a := storeFailure(t)
	h := newMuxWith(a)
	if rec := post(h, "/api/auth/register", regBody); rec.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", rec.Code)
	}
	if len(a.data.Users) != 0 {
		t.Fatal("pengguna harus dibatalkan dari memori")
	}
}

func TestLoginAndLogoutRollbackWhenStoreFails(t *testing.T) {
	a := storeFailure(t)
	a.data.Users["budi@example.com"] = userRec{Email: "budi@example.com", PasswordHash: mustHash(t, "rahasia123")}
	h := newMuxWith(a)
	rec := post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)
	if rec.Code != http.StatusInternalServerError || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("login: %d cookies=%v", rec.Code, rec.Result().Cookies())
	}
	if len(a.data.Sessions) != 0 {
		t.Fatal("sesi harus dibatalkan")
	}

	a.data.Sessions[hashToken("tok")] = sessionRec{Email: "budi@example.com", ExpiresAt: time.Now().Add(time.Hour)}
	rec = post(h, "/api/auth/logout", `{}`, &http.Cookie{Name: sessionCookie, Value: "tok"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("logout: %d", rec.Code)
	}
	if _, ok := a.data.Sessions[hashToken("tok")]; !ok {
		t.Fatal("sesi harus dipulihkan bila logout gagal tersimpan")
	}
}

func mustHash(t *testing.T, pw string) string {
	t.Helper()
	h, err := hashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestLoginLockoutPerEmail(t *testing.T) {
	a := newMemoryAuthService()
	now := time.Now()
	a.now = func() time.Time { return now }
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)

	bad := `{"email":"budi@example.com","password":"salah-salah"}`
	for i := 0; i < loginFailLimit; i++ {
		if rec := post(h, "/api/auth/login", bad); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: %d", i, rec.Code)
		}
	}
	rec := post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("akun harus terkunci sementara: %d", rec.Code)
	}
	now = now.Add(16 * time.Minute)
	if rec := post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`); rec.Code != http.StatusOK {
		t.Fatalf("kunci harus berakhir: %d", rec.Code)
	}
}

func TestLoginRateLimitPerIP(t *testing.T) {
	h := newMux()
	for i := 0; i < loginIPLimit; i++ {
		// email berbeda agar yang diuji batas per IP, bukan kunci per email
		body := `{"email":"u` + strings.Repeat("x", i) + `@example.com","password":"salah-salah"}`
		if rec := post(h, "/api/auth/login", body); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: %d", i, rec.Code)
		}
	}
	if rec := post(h, "/api/auth/login", `{"email":"lain@example.com","password":"x"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", rec.Code)
	}
}

func TestRegisterRateLimitPerIP(t *testing.T) {
	h := newMux()
	for i := 0; i < registerLimit; i++ {
		post(h, "/api/auth/register", `{`)
	}
	if rec := post(h, "/api/auth/register", regBody); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", rec.Code)
	}
}

func TestTrustProxyUsesForwardedIP(t *testing.T) {
	a := newMemoryAuthService()
	a.trustProxy = true
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.9")
	if got := a.clientIP(req); got != "203.0.113.9" {
		t.Fatalf("got %s", got)
	}
	a.trustProxy = false
	if got := a.clientIP(req); got != "10.0.0.1" {
		t.Fatalf("got %s", got)
	}
}

func TestConcurrentLoginCannotExceedEmailLimit(t *testing.T) {
	a := newMemoryAuthService()
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)

	const n = loginIPLimit - 1 // di bawah batas per IP agar yang diuji hanya kunci per email
	codes := make(chan int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes <- post(h, "/api/auth/login", `{"email":"budi@example.com","password":"salah-salah"}`).Code
		}()
	}
	close(start)
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[http.StatusUnauthorized] != loginFailLimit || got[http.StatusTooManyRequests] != n-loginFailLimit {
		t.Fatalf("hasil login serentak: %v", got)
	}
}

func TestSuccessfulLoginResetsEmailCounter(t *testing.T) {
	h := newMux()
	post(h, "/api/auth/register", regBody)
	good := `{"email":"budi@example.com","password":"rahasia123"}`
	for i := 0; i < loginFailLimit+3; i++ {
		if rec := post(h, "/api/auth/login", good); rec.Code != http.StatusOK {
			t.Fatalf("login sah ke-%d: %d", i, rec.Code)
		}
	}
}

func TestIPv6GroupedBy64(t *testing.T) {
	a := newMemoryAuthService()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "[2001:db8:1:2:aaaa::1]:80"
	k1 := a.clientIP(req)
	req.RemoteAddr = "[2001:db8:1:2:bbbb::9]:80"
	k2 := a.clientIP(req)
	req.RemoteAddr = "[2001:db8:1:3::1]:80"
	k3 := a.clientIP(req)
	if k1 != k2 || k1 == k3 {
		t.Fatalf("pengelompokan /64 salah: %s %s %s", k1, k2, k3)
	}
}

func postFrom(h http.Handler, remote, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRegisterGlobalRateLimit(t *testing.T) {
	h := newMux()
	for i := 0; i < registerGlobalLimit; i++ {
		postFrom(h, fmt.Sprintf("10.0.%d.%d:1", i/200, i%200), "/api/auth/register", `{`)
	}
	if rec := postFrom(h, "10.9.9.9:1", "/api/auth/register", `{`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429 dari batas global, got %d", rec.Code)
	}
}

func TestRegisterStopsAtMaxUsers(t *testing.T) {
	a := newMemoryAuthService()
	a.maxUsers = 1
	h := newMuxWith(a)
	if rec := post(h, "/api/auth/register", regBody); rec.Code != http.StatusCreated {
		t.Fatalf("pertama: %d", rec.Code)
	}
	if rec := post(h, "/api/auth/register", `{"email":"lain@example.com","password":"rahasia123"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503, got %d", rec.Code)
	}
}

func TestRateLimiterMapIsBounded(t *testing.T) {
	now := time.Now()
	l := newRateLimiter(1, time.Minute, func() time.Time { return now })
	l.maxKeys = 3
	for _, k := range []string{"a", "b", "c"} {
		if !l.allow(k) {
			t.Fatalf("kunci %s harus diterima", k)
		}
	}
	if l.allow("d") {
		t.Fatal("kunci baru harus ditolak saat map penuh")
	}
	if len(l.hits) != 3 {
		t.Fatalf("map tumbuh: %d", len(l.hits))
	}
	now = now.Add(2 * time.Minute) // semua kedaluwarsa, ruang kembali tersedia
	if !l.allow("d") {
		t.Fatal("kunci baru harus diterima setelah pembersihan")
	}
}

func TestPasswordLengthCountsCharacters(t *testing.T) {
	h := newMux()
	ok := `{"email":"a@example.com","password":"` + strings.Repeat("é", 128) + `"}`
	if rec := post(h, "/api/auth/register", ok); rec.Code != http.StatusCreated {
		t.Fatalf("128 karakter multibyte: %d", rec.Code)
	}
	long := `{"email":"b@example.com","password":"` + strings.Repeat("é", 129) + `"}`
	if rec := post(h, "/api/auth/register", long); rec.Code != http.StatusBadRequest {
		t.Fatalf("129 karakter: %d", rec.Code)
	}
}

func TestPersistLeavesNoTempFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	a, err := newAuthService(path)
	if err != nil {
		t.Fatal(err)
	}
	post(newMuxWith(a), "/api/auth/register", regBody)
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("berkas sementara tersisa: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "budi@example.com") {
		t.Fatalf("auth.json tidak berisi pengguna: %v %s", err, b)
	}
}

func TestHashingBusyReturns503(t *testing.T) {
	a := newMemoryAuthService()
	a.hashSem = make(chan struct{}, 1)
	a.hashWait = 10 * time.Millisecond
	a.hashSem <- struct{}{} // slot terpakai
	h := newMuxWith(a)
	rec := post(h, "/api/auth/register", regBody)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("register: want 503, got %d", rec.Code)
	}
	rec = post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("login: want 503, got %d", rec.Code)
	}
}

func TestDuplicateRegisterSkipsHashing(t *testing.T) {
	a := newMemoryAuthService()
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)
	a.hashSem = make(chan struct{}, 1)
	a.hashSem <- struct{}{} // bila hashing dicoba, akan 503
	if rec := post(h, "/api/auth/register", regBody); rec.Code != http.StatusConflict {
		t.Fatalf("want 409 tanpa hashing, got %d", rec.Code)
	}
}

func TestSessionsPerUserCapped(t *testing.T) {
	a := newMemoryAuthService()
	now := time.Now()
	a.now = func() time.Time { return now }
	h := newMuxWith(a)
	post(h, "/api/auth/register", regBody)
	var cookies []*http.Cookie
	for i := 0; i < maxSessionsPerUser+2; i++ {
		now = now.Add(time.Second)
		cookies = append(cookies, sessionCookieOf(t, post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)))
	}
	if len(a.data.Sessions) != maxSessionsPerUser {
		t.Fatalf("sesi tersimpan %d, want %d", len(a.data.Sessions), maxSessionsPerUser)
	}
	if rec := me(h, cookies[0]); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sesi tertua harus dikeluarkan: %d", rec.Code)
	}
	if rec := me(h, cookies[len(cookies)-1]); rec.Code != http.StatusOK {
		t.Fatalf("sesi terbaru harus berlaku: %d", rec.Code)
	}
}

func TestInputHardening(t *testing.T) {
	h := newMux()
	cases := []struct{ name, body string }{
		{"field tak dikenal", `{"email":"a@example.com","password":"rahasia123","admin":true}`},
		{"data sisa", `{"email":"a@example.com","password":"rahasia123"} {"x":1}`},
		{"karakter kontrol di nama", `{"email":"a@example.com","nama":"Bu\u0000di","password":"rahasia123"}`},
		{"nama terlalu panjang", `{"email":"a@example.com","nama":"` + strings.Repeat("x", 101) + `","password":"rahasia123"}`},
	}
	for _, tc := range cases {
		if rec := post(h, "/api/auth/register", tc.body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400 got %d", tc.name, rec.Code)
		}
	}
	// 100 rune multibyte (>100 byte) harus diterima: batas dihitung dalam karakter
	body := `{"email":"a@example.com","nama":"` + strings.Repeat("é", 100) + `","password":"rahasia123"}`
	if rec := post(h, "/api/auth/register", body); rec.Code != http.StatusCreated {
		t.Errorf("nama 100 karakter: want 201 got %d", rec.Code)
	}
	big := `{"email":"b@example.com","password":"` + strings.Repeat("x", maxBodyBytes) + `"}`
	if rec := post(h, "/api/auth/register", big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("body besar: want 413 got %d", rec.Code)
	}
}

func TestResponsesAreNoStoreAndForcedSecure(t *testing.T) {
	a := newMemoryAuthService()
	a.secureCookie = true
	h := newMuxWith(a)
	if rec := me(h); rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control: %q", rec.Header().Get("Cache-Control"))
	}
	post(h, "/api/auth/register", regBody)
	rec := post(h, "/api/auth/login", `{"email":"budi@example.com","password":"rahasia123"}`)
	if c := sessionCookieOf(t, rec); !c.Secure {
		t.Fatal("COOKIE_SECURE harus memaksa Secure")
	}
}
