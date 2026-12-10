package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s: %v", url, err)
	}
	return resp, string(body)
}

// TestMainFlow menjalankan alur utama pengguna terhadap server HTTP sungguhan:
// membuka halaman utama, lalu memeriksa health check.
func TestMainFlow(t *testing.T) {
	srv := httptest.NewServer(newMux())
	defer srv.Close()

	resp, body := get(t, srv.URL+"/")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /: expected 200, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("GET /: expected text/html, got %q", ct)
	}
	if !strings.Contains(body, "<title>Website Pembukuan</title>") {
		t.Fatalf("GET /: title not found in body: %s", body)
	}

	resp, body = get(t, srv.URL+"/health")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health: expected 200, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("GET /health: expected application/json, got %q", ct)
	}
	if strings.TrimSpace(body) != `{"ok":true}` {
		t.Fatalf("GET /health: unexpected body %s", body)
	}
}

func TestIndexHTMLExplicitPath(t *testing.T) {
	srv := httptest.NewServer(newMux())
	defer srv.Close()

	// http.FileServer mengalihkan /index.html ke /; client mengikuti redirect.
	resp, body := get(t, srv.URL+"/index.html")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /index.html: expected 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(body, "Website Pembukuan") {
		t.Fatalf("GET /index.html: title not found in body: %s", body)
	}
}

func TestUnknownPathNotFound(t *testing.T) {
	srv := httptest.NewServer(newMux())
	defer srv.Close()

	resp, _ := get(t, srv.URL+"/tidak-ada")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
}

func TestHealthRejectsNonGet(t *testing.T) {
	srv := httptest.NewServer(newMux())
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/health", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("POST /health: %v", err)
	}
	defer resp.Body.Close()
	// Rute "GET /health" tidak cocok untuk POST, sehingga jatuh ke file server.
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("POST /health: expected non-200, got %d", resp.StatusCode)
	}
}
