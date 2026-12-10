package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAccessControl(t *testing.T) {
	mux := newMuxWithTokens(parseTokens("v:viewer, a:admin,bad:root,:admin"))
	cases := []struct {
		name, path, auth string
		want             int
	}{
		{"no token", "/api/me", "", http.StatusUnauthorized},
		{"wrong token", "/api/me", "Bearer nope", http.StatusUnauthorized},
		{"unknown role ignored", "/api/me", "Bearer bad", http.StatusUnauthorized},
		{"viewer me", "/api/me", "Bearer v", http.StatusOK},
		{"viewer admin", "/api/admin/ping", "Bearer v", http.StatusForbidden},
		{"admin admin", "/api/admin/ping", "Bearer a", http.StatusOK},
		{"no token admin", "/api/admin/ping", "", http.StatusUnauthorized},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.auth != "" {
				req.Header.Set("Authorization", c.auth)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("expected %d, got %d", c.want, rec.Code)
			}
		})
	}
}

func TestHealthStaysPublic(t *testing.T) {
	rec := httptest.NewRecorder()
	newMuxWithTokens(nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}
