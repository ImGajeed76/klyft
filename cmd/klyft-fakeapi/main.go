// Command klyft-fakeapi is a stand-in upstream for developing against.
//
// It serves Skiff, an invented deployment service: projects contain
// environments, and a deployment puts a version of a service into one. Nothing
// it returns exists. There is no Skiff to point klyft at, which is the point,
// since developing klyft should never require something that can really deploy.
//
// It is matched to examples/skiff and to the docs, so a reader can run both and
// see exactly what is written down.
package main

import (
	"flag"
	"log"
	"log/slog"
	"net/http"
	"time"

	"github.com/ImGajeed76/klyft/internal/skiff"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8500", "address to listen on")
	slow := flag.Duration("slow", 0, "delay every response, to see loading behaviour")
	flag.Parse()

	api := skiff.New()

	srv := &http.Server{
		Addr: *addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if *slow > 0 {
				time.Sleep(*slow)
			}
			slog.Info("Skiff request", "method", r.Method, "path", r.URL.Path)
			api.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("fake Skiff upstream on http://%s/v1", *addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
