// Command surveyos serves a built employee workspace behind the HTTPS edge.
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

	"github.com/TechSolvd/SurveyOS-go/internal/employee"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	cfg := employee.Config{Origin: os.Getenv("SURVEYOS_ORIGIN"), Issuer: os.Getenv("KINDE_ISSUER"), ClientID: os.Getenv("KINDE_CLIENT_ID"), ClientSecret: os.Getenv("KINDE_CLIENT_SECRET")}
	dsn := os.Getenv("SURVEYOS_DATABASE_URL")
	if cfg.Origin == "" || cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" || dsn == "" {
		return errors.New("missing employee service configuration")
	}
	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	config.ConnConfig.RuntimeParams["lock_timeout"] = "2000"
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "10000"
	pool, err := pgxpool.NewWithConfig(startup, config)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	if !ready(startup, pool) {
		return errors.New("database unavailable, unmigrated or incorrect runtime privileges")
	}
	handler, err := employee.New(startup, cfg, pool, os.DirFS("web/dist"))
	if err != nil {
		return errors.New("cannot initialize employee sign-in or web assets")
	}
	cancel()
	address := os.Getenv("SURVEYOS_LISTEN")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	health := &http.Server{Addr: "127.0.0.1:8081", Handler: probes(func(ctx context.Context) bool { return ready(ctx, pool) }), ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 10 * time.Second}
	done := make(chan error, 2)
	for _, server := range []*http.Server{srv, health} {
		go func() { done <- server.ListenAndServe() }()
	}
	var result error
	select {
	case <-ctx.Done():
	case <-done:
		result = errors.New("employee server stopped unexpectedly")
	}
	shutdown, stopShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer stopShutdown()
	for _, server := range []*http.Server{health, srv} {
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			result = errors.New("shutdown deadline exceeded")
		}
	}
	return result
}

func ready(ctx context.Context, pool *pgxpool.Pool) bool {
	var permitted bool
	err := pool.QueryRow(ctx, `SELECT has_table_privilege('audit_events','INSERT')
 AND NOT has_table_privilege('audit_events','UPDATE,DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('external_identities','INSERT,UPDATE')
 AND NOT has_table_privilege('external_identities','DELETE,TRUNCATE')
 AND NOT has_any_column_privilege('audit_events','UPDATE')
 AND NOT has_column_privilege('audit_events','change_facts','SELECT')
 AND has_table_privilege('command_receipts','INSERT')
 AND has_table_privilege('sessions','INSERT')
 AND has_column_privilege('staff','version','UPDATE')
 AND has_table_privilege('current_employee_scope','SELECT')`).Scan(&permitted)

	return err == nil && permitted
}

func probes(check func(context.Context) bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /live", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if !check(ctx) {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
	return mux
}
