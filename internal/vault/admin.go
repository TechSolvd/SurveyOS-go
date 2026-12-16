package vault

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/access/postgres/sqlcgen"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrReplacementProbe means validation failed before credentials changed.
var ErrReplacementProbe = fmt.Errorf("replacement probe failed: %w", access.ErrUnavailable)

type Command struct {
	Action, ID, Destination, Name, Kind, Endpoint, Region, Bucket, AccessKey, SecretKey string
	PathStyle                                                                           bool
}
type Result struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

func (c Command) digest(expected int64) ([]byte, error) {
	data, _ := json.Marshal([]any{expected, c})
	if c.AccessKey != "" || c.SecretKey != "" {
		key, err := master()
		if err != nil {
			return nil, err
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("storage.receipt.v1"))
		mac.Write(data)
		return mac.Sum(nil), nil
	}
	h := sha256.Sum256(data)
	return h[:], nil
}

type prepared struct {
	encrypted []byte
	health    string
}

func (s *Service) prepare(ctx context.Context, c Command, id string) (prepared, error) {
	var p prepared
	cfg := storage.Config{Kind: c.Kind, Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, PathStyle: c.PathStyle, AccessKey: c.AccessKey, SecretKey: c.SecretKey}
	switch c.Action {
	case "create":
		if strings.TrimSpace(c.Name) == "" || utf8.RuneCountInString(c.Name) > 100 {
			return p, access.ErrInvalid
		}
	case "probe", "rotate":
		var err error
		cfg, err = s.config(ctx, id, c.Action == "probe")
		if err != nil {
			return p, err
		}
		if c.Action == "rotate" {
			if cfg.Kind != "s3" {
				return p, access.ErrInvalid
			}
			cfg.AccessKey, cfg.SecretKey = c.AccessKey, c.SecretKey
		}
	default:
		return p, nil
	}
	adapter, err := s.adapter(cfg)
	if err != nil {
		return p, access.ErrInvalid
	}
	if c.Action != "probe" {
		p.encrypted, err = seal(id, cfg)
		if err != nil {
			return p, err
		}
	}
	if c.Action != "create" {
		p.health = "healthy"
		if adapter.Probe(ctx) != nil {
			if c.Action == "rotate" {
				return p, ErrReplacementProbe
			}
			p.health = "failed"
		}
	}
	return p, nil
}

// Serialize configuration commands on one root. Probes run between two
// authorization checks, outside locks. Replays never depend on remote I/O.
func (s *Service) Change(ctx context.Context, h [32]byte, c Command, expected int64, key, request string) (Result, error) {
	var out Result
	if _, err := sqlcgen.New(s.Pool).StorageAdministrator(ctx, h[:]); err != nil {
		return out, denied(err)
	}
	digest, err := c.digest(expected)
	if err != nil {
		return out, err
	}
	id := c.ID
	if c.Action == "create" || c.Action == "migrate" {
		id = uuid.NewString()
	}
	var p prepared
	for pass := 0; pass < 2; pass++ {
		replay := false
		err = s.transaction(ctx, func(tx pgx.Tx) error {
			replay = false
			out = Result{}
			var version int64
			if err := tx.QueryRow(ctx, "SELECT version FROM storage_settings FOR UPDATE").Scan(&version); err != nil {
				return err
			}
			q := sqlcgen.New(tx)
			actor, err := q.StorageAdministrator(ctx, h[:])
			if err != nil {
				return denied(err)
			}
			lock := sha256.Sum256([]byte(actor + "|storage.manage|" + key))
			if err = q.LockRoleCommand(ctx, int64(binary.BigEndian.Uint64(lock[:8]))); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "SELECT 1 FROM staff WHERE id=$1 FOR SHARE", actor); err != nil {
				return err
			}
			if _, err = q.LockActorSession(ctx, h[:]); err != nil {
				return denied(err)
			}
			if staff, err := q.StorageAdministrator(ctx, h[:]); err != nil || staff != actor {
				return access.ErrForbidden
			}
			if _, err = tx.Exec(ctx, "DELETE FROM command_receipts WHERE staff_id=$1 AND operation='storage.manage' AND request_key=$2 AND expires_at<=statement_timestamp()", actor, key); err != nil {
				return err
			}
			var original []byte
			err = tx.QueryRow(ctx, "SELECT request_hash,resource_id::text,result_version FROM command_receipts WHERE staff_id=$1 AND operation='storage.manage' AND request_key=$2", actor, key).Scan(&original, &out.ID, &out.Version)
			if err == nil {
				if !bytes.Equal(original, digest) {
					return access.ErrConflict
				}
				replay = true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if expected != version {
				return access.ErrStale
			}
			if pass == 0 {
				return nil
			}
			if err = apply(ctx, tx, c, id, p); err != nil {
				return err
			}
			out = Result{id, version + 1}
			if _, err = tx.Exec(ctx, "UPDATE storage_settings SET version=version+1"); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO command_receipts(staff_id,operation,request_key,request_hash,resource_id,result_version,status_code)
 VALUES($1,'storage.manage',$2,$3,$4,$5,200)`, actor, key, digest, id, out.Version); err != nil {
				return err
			}
			outcome := "success"
			if p.health == "failed" {
				outcome = "failed"
			}
			_, err = tx.Exec(ctx, `INSERT INTO audit_events(request_id,actor_id,action,target_kind,target_id,target_version,outcome)
 VALUES($1,$2,$3,'storage',$4,$5,$6)`, request, actor, "storage."+c.Action, id, out.Version, outcome)
			return err
		})
		if err != nil || replay || pass == 1 {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return Result{}, access.ErrConflict
			}
			return out, err
		}
		p, err = s.prepare(ctx, c, id)
		if err != nil {
			return Result{}, err
		}
	}
	return out, nil
}

func (s *Service) transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	for attempt := 0; ; attempt++ {
		err := pgx.BeginFunc(ctx, s.Pool, fn)
		var pg *pgconn.PgError
		if attempt >= 2 || ctx.Err() != nil || !errors.As(err, &pg) || (pg.Code != "40P01" && pg.Code != "40001") {
			return err
		}
	}
}
