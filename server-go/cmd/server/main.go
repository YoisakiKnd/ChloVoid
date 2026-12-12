package main

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"log"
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

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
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
	flag.Parse()
	token := strings.TrimSpace(os.Getenv("CHLOVOID_TOKEN"))
	if token == "" {
		return errors.New("set CHLOVOID_TOKEN to start the server")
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
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 40 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second,
	}
	result := make(chan error, 1)
	go func() {
		log.Printf("ChloVoid listening on %s with vault %s", *listen, vault.Dir())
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
