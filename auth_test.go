package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func postLogin(body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)
	return rec
}

func TestLoginPage(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/login.html", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `id="login-form"`) {
		t.Fatalf("expected login form in body, got %s", rec.Body.String())
	}
}

func TestLoginNotConfigured(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "")
	t.Setenv("AUTH_PASSWORD", "")
	if rec := postLogin(`{"username":"a","password":"b"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
}

func TestLogin(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")

	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"valid", `{"username":"admin","password":"rahasia"}`, http.StatusOK},
		{"password salah", `{"username":"admin","password":"salah"}`, http.StatusUnauthorized},
		{"username salah", `{"username":"bukan","password":"rahasia"}`, http.StatusUnauthorized},
		{"kosong", `{"username":"","password":""}`, http.StatusBadRequest},
		{"bukan json", `bukan json`, http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := postLogin(tc.body)
			if rec.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, rec.Code, rec.Body.String())
			}
			var cookie *http.Cookie
			for _, c := range rec.Result().Cookies() {
				if c.Name == sessionCookie {
					cookie = c
				}
			}
			if tc.status == http.StatusOK {
				if cookie == nil || cookie.Value == "" || !cookie.HttpOnly {
					t.Fatalf("expected HttpOnly session cookie, got %v", cookie)
				}
			} else if cookie != nil {
				t.Fatalf("unexpected session cookie on failure")
			}
		})
	}
}

func loginVia(h http.Handler, remote, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.RemoteAddr = remote
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLoginRequiresJSONContentType(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	body := `{"username":"admin","password":"rahasia"}`

	for _, ct := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		rec := loginVia(newMux(), "10.0.0.1:1000", ct, body)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("content-type %q: expected 415, got %d", ct, rec.Code)
		}
	}
	if rec := loginVia(newMux(), "10.0.0.1:1000", "application/json; charset=utf-8", body); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with charset param, got %d", rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	h := newMux()
	bad := `{"username":"admin","password":"salah"}`
	good := `{"username":"admin","password":"rahasia"}`

	for i := 0; i < maxFailures; i++ {
		if rec := loginVia(h, "10.0.0.1:1000", "application/json", bad); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, rec.Code)
		}
	}
	// IP yang sudah diblokir ditolak, bahkan dengan kredensial benar.
	rec := loginVia(h, "10.0.0.1:2000", "application/json", good)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
	// IP lain tidak terpengaruh.
	if rec := loginVia(h, "10.0.0.2:1000", "application/json", good); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for other IP, got %d", rec.Code)
	}
}

func TestLoginRateLimitExpires(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	a := newAuthHandler()
	now := time.Now()
	a.now = func() time.Time { return now }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", a.login)

	for i := 0; i < maxFailures; i++ {
		loginVia(mux, "10.0.0.1:1", "application/json", `{"username":"admin","password":"x"}`)
	}
	good := `{"username":"admin","password":"rahasia"}`
	if rec := loginVia(mux, "10.0.0.1:1", "application/json", good); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
	now = now.Add(failureWindow + time.Second)
	if rec := loginVia(mux, "10.0.0.1:1", "application/json", good); rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after window, got %d", rec.Code)
	}
	if len(a.failures) != 0 {
		t.Fatalf("expected failures to be cleaned, got %d", len(a.failures))
	}
}

func TestLoginRateLimitConcurrent(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	h := newMux()

	const n = 200
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- loginVia(h, "10.0.0.1:1000", "application/json", `{"username":"admin","password":"salah"}`).Code
		}()
	}
	wg.Wait()
	close(codes)

	counts := map[int]int{}
	for c := range codes {
		counts[c]++
	}
	if counts[http.StatusUnauthorized] != maxFailures || counts[http.StatusTooManyRequests] != n-maxFailures {
		t.Fatalf("expected %d x 401 and %d x 429, got %v", maxFailures, n-maxFailures, counts)
	}
}

func TestLoginSuccessDoesNotConsumeBudget(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	h := newMux()
	good := `{"username":"admin","password":"rahasia"}`

	for i := 0; i < maxFailures*3; i++ {
		if rec := loginVia(h, "10.0.0.1:1000", "application/json", good); rec.Code != http.StatusOK {
			t.Fatalf("login %d: expected 200, got %d", i, rec.Code)
		}
	}
}

func TestLoginGlobalRateLimit(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	h := newMux()

	for i := 0; i < maxGlobalFailures; i++ {
		remote := fmt.Sprintf("10.0.%d.%d:1000", i/250, i%250+1)
		if rec := loginVia(h, remote, "application/json", `{"username":"admin","password":"salah"}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, rec.Code)
		}
	}
	rec := loginVia(h, "192.168.1.1:1000", "application/json", `{"username":"admin","password":"rahasia"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 from global limit, got %d", rec.Code)
	}
}

func TestClientIPGroupsIPv6(t *testing.T) {
	key := func(remote string) string {
		return clientIP(&http.Request{RemoteAddr: remote})
	}
	if key("[2001:db8:1:2::1]:80") != key("[2001:db8:1:2:ffff::9]:81") {
		t.Fatal("addresses in the same /64 should share a key")
	}
	if key("[2001:db8:1:2::1]:80") == key("[2001:db8:1:3::1]:80") {
		t.Fatal("different /64 prefixes should not share a key")
	}
	if key("10.0.0.1:80") == key("10.0.0.2:80") {
		t.Fatal("different IPv4 addresses should not share a key")
	}
}

func TestSessionTTLAndCleanup(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	a := newAuthHandler()
	now := time.Now()
	a.now = func() time.Time { return now }
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", a.login)
	good := `{"username":"admin","password":"rahasia"}`

	rec := loginVia(mux, "10.0.0.1:1", "application/json", good)
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil || cookie.MaxAge != int(sessionTTL.Seconds()) {
		t.Fatalf("expected session cookie with MaxAge, got %v", cookie)
	}
	if !a.valid(cookie.Value) {
		t.Fatal("session should be valid before TTL")
	}

	now = now.Add(sessionTTL + time.Second)
	if a.valid(cookie.Value) {
		t.Fatal("session should expire after TTL")
	}
	loginVia(mux, "10.0.0.1:1", "application/json", good)
	if len(a.sessions) != 1 {
		t.Fatalf("expected expired session to be swept, have %d sessions", len(a.sessions))
	}
}

func TestLogout(t *testing.T) {
	t.Setenv("AUTH_USERNAME", "admin")
	t.Setenv("AUTH_PASSWORD", "rahasia")
	a := newAuthHandler()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", a.login)
	mux.HandleFunc("POST /api/logout", a.logout)

	rec := loginVia(mux, "10.0.0.1:1", "application/json", `{"username":"admin","password":"rahasia"}`)
	cookie := rec.Result().Cookies()[0]

	req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	req.AddCookie(cookie)
	out := httptest.NewRecorder()
	mux.ServeHTTP(out, req)

	if out.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", out.Code)
	}
	if a.valid(cookie.Value) {
		t.Fatal("session should be removed after logout")
	}
	if cs := out.Result().Cookies(); len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Fatalf("expected cookie to be cleared, got %v", cs)
	}
}

func TestEqualHashed(t *testing.T) {
	if !equalHashed("abc", "abc") || equalHashed("abc", "abcd") || equalHashed("", "abc") {
		t.Fatal("unexpected equalHashed result")
	}
}

func TestLoginWrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/login", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
