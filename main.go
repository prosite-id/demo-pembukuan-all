package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
)

//go:embed public
var publicFiles embed.FS

func newMux() http.Handler {
	return newMuxWithTokens(parseTokens(os.Getenv("API_TOKENS")))
}

func newMuxWithTokens(tokens map[string]string) http.Handler {
	mux := http.NewServeMux()
	anyRole := requireRole(tokens, RoleViewer, RoleAccountant, RoleAdmin)
	adminOnly := requireRole(tokens, RoleAdmin)
	mux.Handle("GET /api/me", anyRole(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role, _ := roleOf(tokens, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"role":"` + role + `"}`))
	})))
	mux.Handle("GET /api/admin/ping", adminOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	sub, err := fs.Sub(publicFiles, "public")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return mux
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Listening on :%s", port)
	if err := http.ListenAndServe(":"+port, newMux()); err != nil {
		log.Fatal(err)
	}
}
