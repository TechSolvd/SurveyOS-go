// Package vault manages storage locations and asynchronous document work.
package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	Pool    *pgxpool.Pool
	Adapter func(storage.Config) (storage.Store, error)
}

func (s *Service) adapter(c storage.Config) (storage.Store, error) {
	if s.Adapter != nil {
		return s.Adapter(c)
	}
	return storage.Open(c)
}

type Backend struct {
	References  int64 `json:"references"`
	Pending     int64 `json:"pendingUploads"`
	Orphans     int64 `json:"orphans"`
	Unavailable int64 `json:"unavailable"`
	Corrupt     int64 `json:"corrupt"`
	Verified    int64 `json:"verified"`

	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	PathStyle bool   `json:"pathStyle"`
	Enabled   bool   `json:"enabled"`
	Primary   bool   `json:"primary"`
	Health    string `json:"health"`
}
type Job struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	State       string `json:"state"`
	Total       int64  `json:"total"`
	Completed   int64  `json:"completed"`
	Attempts    int    `json:"attempts"`
	Failure     string `json:"failure"`
}
type Status struct {
	Version  int64     `json:"version"`
	Backends []Backend `json:"backends"`
	Jobs     []Job     `json:"jobs"`
}

func (s *Service) Admin(ctx context.Context, h [32]byte) bool {
	_, err := sqlcgen.New(s.Pool).StorageAdministrator(ctx, h[:])
	return err == nil
}

func (s *Service) Status(ctx context.Context, h [32]byte) (Status, error) {
	var out Status
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := sqlcgen.New(tx).StorageAdministrator(ctx, h[:]); err != nil {
			return denied(err)
		}
		if err := tx.QueryRow(ctx, "SELECT version FROM storage_settings").Scan(&out.Version); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT stats.n,
 (SELECT count(*) FROM document_uploads WHERE backend_id=b.id),
 (SELECT count(*) FROM storage_orphans WHERE backend_id=b.id),
 stats.unavailable,stats.corrupt,stats.verified,b.id::text,name,kind,endpoint,region,bucket,path_style,enabled,is_primary,health
 FROM storage_backends b CROSS JOIN LATERAL (
 SELECT count(*) AS n,count(*) FILTER(WHERE integrity='unavailable') AS unavailable,
 count(*) FILTER(WHERE integrity='corrupt') AS corrupt,count(*) FILTER(WHERE integrity='verified') AS verified
 FROM document_versions WHERE backend_id=b.id) stats
 WHERE b.retired_at IS NULL ORDER BY b.name,b.id`)
		if err != nil {
			return err
		}
		out.Backends, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Backend])
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, "SELECT id::text,source::text,destination::text,state,total,completed,attempts,failure FROM storage_jobs ORDER BY state='complete',due_at DESC,id")
		if err != nil {
			return err
		}
		out.Jobs, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Job])
		return err
	})
	return out, err
}
func denied(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return access.ErrForbidden
	}
	return err
}

func master() ([]byte, error) {
	key, err := base64.StdEncoding.Strict().DecodeString(os.Getenv("SURVEYOS_STORAGE_KEY"))
	if err != nil || len(key) != 32 {
		return nil, access.ErrUnavailable
	}
	return key, nil
}
func envelope() (cipher.AEAD, error) {
	key, err := master()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// Bind ciphertext to immutable coordinates as well as the database identity.
func binding(id string, c storage.Config) []byte {
	b, _ := json.Marshal([]any{"storage.v1", id, c.Kind, c.Endpoint, c.Region, c.Bucket, c.PathStyle})
	return b
}
func seal(id string, c storage.Config) ([]byte, error) {
	if c.Kind == "local" {
		return nil, nil
	}
	a, err := envelope()
	if err != nil {
		return nil, err
	}
	data, _ := json.Marshal([2]string{c.AccessKey, c.SecretKey})
	return a.Seal(nil, nil, data, binding(id, c)), nil
}
func unlock(id string, c *storage.Config, b []byte) error {
	if c.Kind == "local" {
		return nil
	}
	a, err := envelope()
	if err != nil {
		return err
	}
	raw, err := a.Open(nil, nil, b, binding(id, *c))
	var pair [2]string
	if err != nil || json.Unmarshal(raw, &pair) != nil {
		return access.ErrUnavailable
	}
	c.AccessKey, c.SecretKey = pair[0], pair[1]
	return nil
}
func (s *Service) config(ctx context.Context, id string, decrypt bool) (storage.Config, error) {
	var c storage.Config
	var data []byte
	err := s.Pool.QueryRow(ctx, "SELECT kind,endpoint,region,bucket,path_style,credentials FROM storage_backends WHERE id=$1 AND retired_at IS NULL", id).Scan(&c.Kind, &c.Endpoint, &c.Region, &c.Bucket, &c.PathStyle, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, access.ErrNotFound
	}
	if err == nil && decrypt {
		err = unlock(id, &c, data)
	}
	return c, err
}

// Disabled locations remain readable while referenced.
func (s *Service) Open(ctx context.Context, id string) (storage.Store, error) {
	c, err := s.config(ctx, id, true)
	if err != nil {
		return nil, err
	}
	return s.adapter(c)
}
