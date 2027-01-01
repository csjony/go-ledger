// Command server runs the ledger HTTP API, and manages its API keys:
//
//	server                                            run the API
//	server keys create -name billing -scopes read,write
//	server keys list
//	server keys revoke 3
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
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
	"github.com/csjony/go-ledger/internal/metrics"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if len(os.Args) > 1 {
		if err := command(os.Args[1:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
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
	port := envOr("PORT", "8080")
	sandbox := "http://127.0.0.1:" + port
	isDemo := os.Getenv("LEDGER_DEMO") == "true"
	if isDemo {
		if err := demo.Seed(ctx, l, demo.Options{SandboxBase: sandbox}); err != nil {
			return err
		}
		log.Info("demo books loaded")
		go every(ctx, 25*time.Second, 5*time.Second, func() {
			if err := demo.Traffic(ctx, l, rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 1))); err != nil {
				log.Warn("demo traffic", "err", err)
			}
		})
	}

	// Without the demo, every route but the health check needs an API key.
	if !isDemo {
		keys, err := l.ListKeys(ctx)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			log.Warn("no API keys yet, so nobody can use the API: run `server keys create -name console -scopes read,write,admin`")
		}
	}

	reg := metrics.New()
	// The webhook worker. In the demo it may call the server itself (the sandbox
	// receiver); otherwise internal addresses are refused.
	client := ledger.NewClient(isDemo || os.Getenv("WEBHOOKS_ALLOW_PRIVATE") == "true")
	go every(ctx, time.Second, 2*time.Second, func() {
		results, err := l.DeliverDue(ctx, client, 20)
		if err != nil && ctx.Err() == nil {
			log.Error("webhook worker", "err", err)
		}
		for _, r := range results {
			outcome := "failed_attempt"
			if r.Succeeded {
				outcome = "succeeded"
			}
			reg.Inc("ledger_webhook_deliveries_total", "outcome", outcome)
		}
	})

	addr := ":" + port
	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.New(l, log, httpapi.Options{Demo: isDemo, NoAuth: isDemo, SandboxBase: sandbox, Metrics: reg}),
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

// every waits for the server to start listening, then runs f at each interval until
// ctx is done.
func every(ctx context.Context, interval, delay time.Duration, f func()) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		f()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
