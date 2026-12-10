package main

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// Peran pengguna, dari yang paling terbatas hingga paling luas.
const (
	RoleViewer     = "viewer"
	RoleAccountant = "accountant"
	RoleAdmin      = "admin"
)

// parseTokens membaca format "token:peran,token:peran" (env API_TOKENS).
// Entri dengan peran tidak dikenal atau token kosong diabaikan.
func parseTokens(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		tok, role, ok := strings.Cut(strings.TrimSpace(part), ":")
		role = strings.TrimSpace(role)
		tok = strings.TrimSpace(tok)
		if !ok || tok == "" {
			continue
		}
		switch role {
		case RoleViewer, RoleAccountant, RoleAdmin:
			out[tok] = role
		}
	}
	return out
}

func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"ok":false,"error":"` + msg + `"}`))
}

// roleOf mencari peran untuk bearer token di header Authorization.
func roleOf(tokens map[string]string, r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return "", false
	}
	given := []byte(strings.TrimSpace(h[len(prefix):]))
	found := ""
	for tok, role := range tokens {
		if subtle.ConstantTimeCompare(given, []byte(tok)) == 1 {
			found = role
		}
	}
	return found, found != ""
}

// requireRole menolak 401 bila tidak terautentikasi dan 403 bila peran tidak diizinkan.
func requireRole(tokens map[string]string, allowed ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role, ok := roleOf(tokens, r)
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				writeJSONError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			for _, a := range allowed {
				if role == a {
					next.ServeHTTP(w, r)
					return
				}
			}
			writeJSONError(w, http.StatusForbidden, "forbidden")
		})
	}
}
