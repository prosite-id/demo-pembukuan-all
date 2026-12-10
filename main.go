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

// newMux membuat handler dengan penyimpanan auth di memori (dipakai test).
func newMux() http.Handler {
	return newMuxWith(newMemoryAuthService())
}

func newMuxWith(auth *authService) http.Handler {
	mux := http.NewServeMux()
	auth.routes(mux)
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
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	auth, err := openAuthService(dataDir)
	if err != nil {
		log.Fatal(err)
	}
	auth.configureFromEnv()
	if err := http.ListenAndServe(":"+port, newMuxWith(auth)); err != nil {
		log.Fatal(err)
	}
}
