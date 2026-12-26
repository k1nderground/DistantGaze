package main

import (
	"context"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/k1nderground/DistantGaze/core/internal/api"
	"github.com/k1nderground/DistantGaze/core/internal/journal"
	"github.com/k1nderground/DistantGaze/core/internal/platform"
	"github.com/k1nderground/DistantGaze/core/internal/store"
	"github.com/k1nderground/DistantGaze/core/web"
)

func main() {
	mode := flag.String("storage", "", "system | portable")
	migrate := flag.String("migrate-to", "", "offline storage migration")
	flag.Parse()
	if *migrate != "" {
		if *migrate != "portable" && *migrate != "system" || !platform.ConfirmMigration(*migrate) {
			os.Exit(1)
		}
		root, err := platform.Root()
		if err != nil || platform.Migrate(root, *migrate) != nil {
			println("Migration failed. Stop Core and choose an empty destination. / Остановите Core и выберите пустой каталог.")
			os.Exit(1)
		}
		return
	}
	for {
		if err := run(*mode); err == nil {
			return
		}
		if !platform.Retry() {
			os.Exit(1)
		}
	}
}
func run(mode string) error {
	root, err := platform.Root()
	if err != nil {
		return err
	}
	return launch(root, mode, platform.Browser)
}

func launch(root, mode string, browser func(context.Context, string) error) error {
	dir, mode, err := platform.Storage(root, mode)
	if err != nil {
		return err
	}
	lock, err := platform.Acquire(dir)
	if err != nil || lock == nil {
		return err
	}
	defer lock.Unlock()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		return err
	}
	defer db.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				journal.Maintain(db.DB, now, false)
			}
		}
	}()
	host := listener.Addr().String()
	handler := api.New(ctx, stop, host, mode, db, web.Assets())
	server := http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384, ErrorLog: log.New(io.Discard, "", 0)}
	failures := make(chan error, 1)
	go func() { failures <- server.Serve(listener) }()
	defer func() {
		stop()
		timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if server.Shutdown(timeout) != nil {
			server.Close()
		}
		handler.Wait()
	}()
	base := "http://" + host
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 15 * time.Second}
	response, err := client.Get(base + "/api/v1/health")
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		return http.ErrServerClosed
	}
	open := func() error { return browser(ctx, base+"/#"+handler.Ticket()) }
	if err = open(); err != nil && ctx.Err() == nil {
		return err
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-failures:
			return err
		case <-tick.C:
			if platform.Requested(dir) {
				for err = open(); err != nil && ctx.Err() == nil && platform.Retry(); err = open() {
				}
			}
		}
	}
}
