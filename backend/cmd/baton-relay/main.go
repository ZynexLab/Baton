package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/relay"
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	listen := flag.String("listen", envOr("BATON_RELAY_LISTEN", "0.0.0.0:8880"), "HTTP listen address (place behind Caddy/Nginx for HTTPS)")
	token := flag.String("token", envOr("BATON_RELAY_TOKEN", ""), "Shared secret token matching baton-hub --relay-token")
	flag.Parse()

	if *token == "" {
		log.Fatal("[baton-relay] --token or BATON_RELAY_TOKEN is required")
	}

	srv := relay.NewServer(*token)
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 15 * time.Second,
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-ctx.Done()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Printf("[baton-relay] listening on %s (tunnel endpoint: /_relay/tunnel)", *listen)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[baton-relay] server error: %v", err)
	}
}
