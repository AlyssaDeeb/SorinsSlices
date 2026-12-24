// Command orderservice is the restaurant's order service. It loads the
// menu, opens the database and answers the routes under /api/v1.
//
//	orderservice -addr localhost:8080 -db slices.db
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AlyssaDeeb/SorinsSlices/internal/api"
	"github.com/AlyssaDeeb/SorinsSlices/internal/menu"
	"github.com/AlyssaDeeb/SorinsSlices/internal/store"
)

func main() {
	addr := flag.String("addr", "localhost:8080", "the address to listen on")
	db := flag.String("db", "slices.db", "the SQLite file to keep orders in")
	menuFile := flag.String("menu", "", "a menu file to use in place of the built-in one")
	flag.Parse()

	// Every line is JSON on standard output, for a collector to pick up (A6).
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(*addr, *db, *menuFile, log); err != nil {
		log.Error("the service stopped", "cause", err.Error())
		os.Exit(1)
	}
}

func run(addr, db, menuFile string, log *slog.Logger) error {
	// The menu is checked before anything else. A bad one stops the
	// service here, with every problem named (M4).
	m, err := menu.Default()
	if menuFile != "" {
		var raw []byte
		if raw, err = os.ReadFile(menuFile); err == nil {
			m, err = menu.Parse(raw)
		}
	}
	if err != nil {
		return err
	}
	st, err := store.Open(db, time.Now)
	if err != nil {
		return err
	}
	defer st.Close()

	srv := &http.Server{
		Addr:              addr,
		Handler:           api.New(m, st, log, time.Now).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	// Ctrl-C lets the requests in flight finish, then stops.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(wait)
	}()

	log.Info("the order service is listening", "addr", addr, "db", db, "items", len(m.Items), "toppings", len(m.Toppings), "promos", len(m.Promos))
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("the order service stopped")
	return nil
}
