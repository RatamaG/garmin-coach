package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
	"github.com/rafaeltamara/garmin-coach/internal/web"
)

func main() {
	cfg := garmin.ConfigFromEnv()
	client := garmin.New(cfg)

	if client.Configured() {
		log.Printf("garmin: Personal API key configured")
	} else {
		log.Printf("garmin: GARMIN_PERSONAL_API_KEY is not set; the dashboard will show setup instructions")
	}

	loc := time.Local
	log.Printf("using timezone %s for “today” (set TZ to change it)", loc)

	srv := web.New(client, loc)
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      45 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	log.Printf("rest coach listening on http://localhost:%s", port)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server: %v", err)
	}
}
