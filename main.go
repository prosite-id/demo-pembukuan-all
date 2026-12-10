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
	return newMuxWithStore(newTransaksiStore(""))
}

func newMuxWithStore(store *transaksiStore) http.Handler {
	mux := http.NewServeMux()
	registerTransaksiRoutes(mux, store)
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
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	store := newTransaksiStore(dataDir)
	log.Printf("Listening on :%s", port)
	if err := http.ListenAndServe(":"+port, newMuxWithStore(store)); err != nil {
		log.Fatal(err)
	}
}
