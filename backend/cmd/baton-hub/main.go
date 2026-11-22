package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ZynexLab/Baton/backend/internal/hub"
	"github.com/ZynexLab/Baton/backend/internal/relay"
	"github.com/ZynexLab/Baton/backend/internal/store"
	"github.com/ZynexLab/Baton/backend/internal/webui"
)

const version = "1.0.0"

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func defaultDataDir() string {
	if v := os.Getenv("BATON_DATA_DIR"); v != "" {
		return v
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "Baton", "hub")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".baton", "hub")
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "migrate-legacy" {
		runMigrate(os.Args[2:])
		return
	}

	args := os.Args[1:]
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fsFlags := flag.NewFlagSet("baton-hub", flag.ExitOnError)
	listen := fsFlags.String("listen", envOr("BATON_LISTEN", "0.0.0.0:8870"), "HTTP listen address")
	dataDir := fsFlags.String("data-dir", defaultDataDir(), "Data directory for SQLite and attachments")
	instanceName := fsFlags.String("name", envOr("BATON_INSTANCE_NAME", "Baton"), "Display name of this Baton instance")
	relayURL := fsFlags.String("relay-url", envOr("BATON_RELAY_URL", ""), "Optional Baton Relay URL (e.g. wss://im.example.com)")
	relayToken := fsFlags.String("relay-token", envOr("BATON_RELAY_TOKEN", ""), "Shared secret token for Baton Relay")
	webDir := fsFlags.String("web-dir", envOr("BATON_WEB_DIR", ""), "Optional directory to serve frontend assets from disk instead of embedded bundle")
	_ = fsFlags.Parse(args)

	st, err := store.Open(*dataDir)
	if err != nil {
		log.Fatalf("[baton-hub] open store: %v", err)
	}
	defer st.Close()

	var staticFS fs.FS = webui.FS()
	if *webDir != "" {
		staticFS = os.DirFS(*webDir)
	}

	var relayClient *relay.HubClient
	relayStatus := func() bool {
		return relayClient != nil && relayClient.Connected()
	}

	srv := hub.NewServer(st, hub.Config{
		InstanceName: *instanceName,
		Version:      version,
		RelayStatus:  relayStatus,
		WebFS:        staticFS,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if *relayURL != "" && *relayToken != "" {
		relayClient = relay.NewHubClient(*relayURL, *relayToken, srv)
		go relayClient.Run(ctx)
		log.Printf("[baton-hub] outbound relay enabled -> %s", *relayURL)
	}

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutCancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	printBanner(*listen, *dataDir, *instanceName)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[baton-hub] listen error: %v", err)
	}
}

func runMigrate(args []string) {
	fsFlags := flag.NewFlagSet("migrate-legacy", flag.ExitOnError)
	dataDir := fsFlags.String("data-dir", defaultDataDir(), "Baton Hub data directory")
	legacyDB := fsFlags.String("db", "", "Path to legacy PersonalIM messages.sqlite3")
	owner := fsFlags.String("owner", "", "Target Baton username that will own imported history")
	_ = fsFlags.Parse(args)

	if *legacyDB == "" || *owner == "" {
		fmt.Fprintln(os.Stderr, "Usage: baton-hub migrate-legacy --db <messages.sqlite3> --owner <username> [--data-dir <dir>]")
		os.Exit(1)
	}
	st, err := store.Open(*dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	rep, err := st.MigrateLegacyPersonalIM(*legacyDB, *owner)
	if err != nil {
		log.Fatalf("migration failed: %v", err)
	}
	fmt.Printf("Migration complete: rooms=%d messages=%d images=%d skipped=%d\n",
		rep.RoomsCreated, rep.MessagesCreated, rep.ImagesImported, rep.Skipped)
}

func printBanner(listen, dataDir, name string) {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		port = "8870"
	}
	log.Printf("[baton-hub] %s v%s starting on %s (data: %s)", name, version, listen, dataDir)
	log.Printf("[baton-hub] Local:   http://127.0.0.1:%s", port)
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				if ipnet, ok := a.(*net.IPNet); ok && ipnet.IP.To4() != nil {
					log.Printf("[baton-hub] LAN:     http://%s:%s", ipnet.IP.String(), port)
				}
			}
		}
	}
}
