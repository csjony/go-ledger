// Command server runs the ledger HTTP API.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/csjony/go-ledger/internal/demo"
	"github.com/csjony/go-ledger/internal/httpapi"
	"github.com/csjony/go-ledger/internal/ledger"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dsn, err := databaseURL()
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	l := ledger.New(pool)
	if err := l.Migrate(ctx); err != nil {
		return err
	}
	isDemo := os.Getenv("LEDGER_DEMO") == "true"
	if isDemo {
		if err := demo.Seed(ctx, l); err != nil {
			return err
		}
		log.Info("demo books loaded")
	}

	addr := ":" + envOr("PORT", "8080")
	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.New(l, log, httpapi.Options{Demo: isDemo}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		// Graceful shutdown: finish in-flight requests before exiting.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		log.Info("shutting down")
		return srv.Shutdown(shutdownCtx)
	}
}

// databaseURL reads DATABASE_URL, or builds it from a Neon connection string
// (NEON_URL) and a database name (DEMO_DB), the way the hosted demo is set up.
func databaseURL() (string, error) {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn, nil
	}
	neon := os.Getenv("NEON_URL")
	if neon == "" {
		return "", errors.New("DATABASE_URL is not set")
	}
	u, err := url.Parse(neon)
	if err != nil {
		return "", errors.New("NEON_URL is not a valid URL")
	}
	u.Path = "/" + envOr("DEMO_DB", "ledger")
	// Neon adds channel_binding=require; pgx would send it to the server as a setting.
	q := u.Query()
	q.Del("channel_binding")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
