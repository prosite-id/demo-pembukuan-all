package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

func TestLoginWrongMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/login", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
