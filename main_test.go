package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealth(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("unexpected body: %s", rec.Body.String())
	}
}

func TestIndex(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Website Pembukuan") {
		t.Fatalf("expected title in body, got %s", rec.Body.String())
	}
}

func TestPages(t *testing.T) {
	pages := []struct{ path, heading, active string }{
		{"/", "<h1>Dasbor</h1>", `<a href="/" aria-current="page">`},
		{"/transaksi.html", "<h1>Transaksi</h1>", `<a href="/transaksi.html" aria-current="page">`},
		{"/akun.html", "<h1>Akun</h1>", `<a href="/akun.html" aria-current="page">`},
		{"/laporan.html", "<h1>Laporan</h1>", `<a href="/laporan.html" aria-current="page">`},
		{"/kontak.html", "<h1>Kontak</h1>", `<a href="/kontak.html" aria-current="page">`},
		{"/pengaturan.html", "<h1>Pengaturan</h1>", `<a href="/pengaturan.html" aria-current="page">`},
	}
	for _, p := range pages {
		t.Run(p.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p.path, nil)
			rec := httptest.NewRecorder()
			newMux().ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", rec.Code)
			}
			body := rec.Body.String()
			if !strings.Contains(body, p.heading) {
				t.Errorf("expected heading %q", p.heading)
			}
			if !strings.Contains(body, p.active) {
				t.Errorf("expected active menu %q", p.active)
			}
			if strings.Count(body, "aria-current=") != 1 {
				t.Errorf("expected exactly one active menu item")
			}
			if !strings.Contains(body, `href="/style.css"`) {
				t.Errorf("expected stylesheet link")
			}
		})
	}
}

func TestStylesheet(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/style.css", nil)
	rec := httptest.NewRecorder()
	newMux().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("unexpected content type: %s", rec.Header().Get("Content-Type"))
	}
}
