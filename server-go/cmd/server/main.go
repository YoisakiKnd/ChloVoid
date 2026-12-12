package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	server "chlovoid/server"
	"chlovoid/server/internal/api"
	"chlovoid/server/internal/index"
	"chlovoid/server/internal/storage"
)

var version = "1.0.0"

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(64 << 20)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(70)
	}
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP listen address")
	dir := flag.String("vault", "vault", "Markdown vault directory")
	state := flag.String("state", ".chlovoid", "directory for the SQLite index")
	zone := flag.String("timezone", "Asia/Shanghai", "IANA timezone used for daily memos")
	showVersion := flag.Bool("version", false, "print build version and exit")
	probe := flag.Bool("check", false, "probe the local /readyz endpoint and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *probe {
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
		res, err := client.Get("http://" + *listen + "/readyz")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 204 {
			return errors.New("not ready")
		}
		return nil
	}
	token := strings.TrimSpace(os.Getenv("CHLOVOID_TOKEN"))
	if secret := os.Getenv("CHLOVOID_TOKEN_FILE"); secret != "" {
		data, err := os.ReadFile(secret)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return errors.New("set CHLOVOID_TOKEN to start the server")
	}
	if len(token) < 32 {
		slog.Warn("short bearer token, provision at least 32 random bytes before deployment")
	}
	location, err := time.LoadLocation(*zone)
	if err != nil {
		return err
	}
	vault, err := storage.Open(*dir, location)
	if err != nil {
		return err
	}
	defer vault.Close()
	lock, err := os.OpenFile(filepath.Join(vault.Dir(), ".chlovoid.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = acquire(lock); err != nil {
		return fmt.Errorf("vault already locked or lock unsupported: %w", err)
	}
	if err := os.MkdirAll(*state, 0700); err != nil {
		return err
	}
	catalog, err := index.Open(filepath.Join(*state, "index.sqlite"))
	if err != nil {
		return err
	}
	defer catalog.Close()
	app := api.New(vault, catalog)
	if err := app.Refresh(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.Maintenance(ctx)
	if err := index.Watch(ctx, vault.Dir(), app.Refresh, app.RefreshFiles); err != nil {
		return err
	}
	web, err := fs.Sub(server.Web, "webdist")
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Addr: *listen, Handler: app.Routes(token, web),
		MaxHeaderBytes: 16 << 10, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 40 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second,
	}
	result := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", *listen, "version", version)
		result <- httpServer.ListenAndServe()
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdown)
	}
}
