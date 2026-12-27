package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	flag.Parse()

	var store TodoStore
	if dbURL := os.Getenv("DATABASE_URL"); dbURL == "" {
		store = NewMemoryStore()
		log.Println("DATABASE_URL not set, using in-memory store")
	} else {
		connectCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		db, err := OpenPostgres(connectCtx, dbURL)
		cancel()
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		store = db
		log.Println("using postgres")
	}

	srv := &server{store: store}

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}

	// stop cleanly on Ctrl+C instead of cutting off requests mid-way
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("listening on %s", *addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
