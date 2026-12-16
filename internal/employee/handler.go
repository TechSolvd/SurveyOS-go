// Package employee composes the single-origin employee UI and API.
package employee

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/TechSolvd/SurveyOS-go/internal/access/kinde"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres"
	"github.com/TechSolvd/SurveyOS-go/internal/httpapi"
	"github.com/TechSolvd/SurveyOS-go/internal/work"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config comes from trusted server configuration. Never derive Origin from a request.
type Config struct {
	Origin       string
	Issuer       string
	ClientID     string
	ClientSecret string
}

// New wires the production adapters and trusted Vite distribution.
// The caller owns pool lifetime and HTTPS termination.
func New(ctx context.Context, cfg Config, pool *pgxpool.Pool, dist fs.FS) (http.Handler, error) {
	if pool == nil || dist == nil {
		return nil, errors.New("incomplete employee dependencies")
	}
	provider, err := kinde.New(ctx, cfg.Issuer, cfg.ClientID, cfg.ClientSecret, cfg.Origin+"/auth/callback")
	if err != nil {
		return nil, err
	}
	sessions := postgres.NewSessions(pool)
	store := postgres.New(pool)
	api, err := httpapi.New(cfg.Origin, provider, sessions, sessions, store, store, &work.Store{Pool: pool})
	if err != nil {
		return nil, err
	}
	api.UseDocuments(pool)
	return routes(api, dist)
}

func routes(api http.Handler, dist fs.FS) (http.Handler, error) {
	index, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Method != http.MethodGet && r.Method != http.MethodHead || path != "/" && !strings.HasPrefix(path, "/assets/") {
			api.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		if path == "/" {
			// Preserve Origin on same-origin writes without sending referrers externally.
			h.Set("Referrer-Policy", "same-origin")
			h.Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(index)
			return
		}
		name := strings.TrimPrefix(path, "/")
		info, err := fs.Stat(dist, name)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFileFS(w, r, dist, name)
	}), nil
}
