package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
)

const sessionCookie = "session"

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// authHandler memvalidasi kredensial terhadap AUTH_USERNAME/AUTH_PASSWORD
// dan menyimpan sesi di memori.
type authHandler struct {
	mu       sync.Mutex
	sessions map[string]struct{}
}

func newAuthHandler() *authHandler {
	return &authHandler{sessions: map[string]struct{}{}}
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func (a *authHandler) login(w http.ResponseWriter, r *http.Request) {
	wantUser := os.Getenv("AUTH_USERNAME")
	wantPass := os.Getenv("AUTH_PASSWORD")
	if wantUser == "" || wantPass == "" {
		writeJSON(w, http.StatusServiceUnavailable, `{"ok":false,"error":"login belum dikonfigurasi"}`)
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

	userOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(wantUser))
	passOK := subtle.ConstantTimeCompare([]byte(req.Password), []byte(wantPass))
	if userOK&passOK != 1 {
		writeJSON(w, http.StatusUnauthorized, `{"ok":false,"error":"username atau password salah"}`)
		return
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		writeJSON(w, http.StatusInternalServerError, `{"ok":false,"error":"gagal membuat sesi"}`)
		return
	}
	token := hex.EncodeToString(buf)
	a.mu.Lock()
	a.sessions[token] = struct{}{}
	a.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
	writeJSON(w, http.StatusOK, `{"ok":true}`)
}
