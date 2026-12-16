package main

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Background work shares the process lifecycle. Only the separate release
// role can mark exact quarantined bytes as ready.
func workers(parent context.Context, pool *pgxpool.Pool) (func(), error) {
	var scanner *pgxpool.Pool
	if dsn := os.Getenv("SURVEYOS_SCANNER_DATABASE_URL"); dsn != "" {
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			return nil, errors.New("invalid scan worker configuration")
		}
		cfg.MaxConns = 2
		cfg.ConnConfig.ConnectTimeout = 5 * time.Second
		cfg.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
		scanner, err = pgxpool.NewWithConfig(parent, cfg)
		if err != nil {
			return nil, errors.New("cannot initialize scan worker")
		}
	}
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	run := func(name string, interval time.Duration, job func(context.Context) error) {
		wg.Go(func() {
			tick := time.NewTicker(interval)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					attempt, stop := context.WithTimeout(ctx, time.Minute)
					err := job(attempt)
					stop()
					if err != nil && ctx.Err() == nil {
						log.Printf("document worker unavailable operation=%s", name)
					}
				}
			}
		})
	}
	store := &vault.Service{Pool: pool}
	run("migration", time.Second, store.Migrate)
	run("reconcile", time.Minute, store.Reconcile)
	run("inspect", 10*time.Second, store.Inspect)
	if scanner != nil {
		release := &vault.Service{Pool: scanner}
		run("scan", time.Second, release.Scan)
	} else {
		log.Print("document scan worker unconfigured, uploads remain quarantined")
	}
	return func() {
		cancel()
		wg.Wait()
		if scanner != nil {
			scanner.Close()
		}
	}, nil
}
