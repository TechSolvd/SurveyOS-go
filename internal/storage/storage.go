// Package storage stores opaque, immutable objects. Callers own authorization,
// unique key allocation, quarantine, integrity verification and retention.
package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Store exposes no direct object URLs, mutable operations or document deletion.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string, limit int64) ([]byte, error)
	Probe(ctx context.Context) error
}

// Config is assembled server-side from a backend and decrypted credentials.
type Config struct {
	Kind, Endpoint, Region, Bucket string
	AccessKey, SecretKey           string `json:"-"`
	PathStyle                      bool
}

func (Config) String() string     { return "[storage configuration]" }
func (c Config) GoString() string { return c.String() }

var (
	errConfig     = errors.New("invalid storage configuration")
	errStorage    = errors.New("storage operation failed")
	bucketPattern = regexp.MustCompile("^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$")
	keyPattern    = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")
)

func validKey(key string) bool {
	return keyPattern.MatchString(key) && !strings.HasPrefix(key, "probe-")
}

// Open constructs an adapter without acquiring any long-lived resources.
func Open(c Config) (Store, error) {
	if !bucketPattern.MatchString(c.Bucket) {
		return nil, errConfig
	}
	switch c.Kind {
	case "local":
		root := os.Getenv("SURVEYOS_STORAGE_ROOT")
		if !filepath.IsAbs(root) || c.Endpoint != "" || c.Region != "" || c.AccessKey != "" || c.SecretKey != "" {
			return nil, errConfig
		}
		return local{root, c.Bucket, syncDirectory}, nil
	case "s3":
		return openS3(c)
	default:
		return nil, errConfig
	}
}

func readBounded(body io.ReadCloser, limit int64) ([]byte, error) {
	if limit <= 0 || limit == math.MaxInt64 {
		body.Close()
		return nil, errStorage
	}
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if closeErr := body.Close(); err != nil || closeErr != nil || int64(len(data)) > limit {
		return nil, errStorage
	}
	return data, nil
}

func probeData() (string, []byte) {
	return "probe-" + rand.Text(), []byte(rand.Text())
}

func checkProbe(got, want []byte, readErr, deleteErr error) error {
	if readErr != nil || deleteErr != nil || !bytes.Equal(got, want) {
		return errStorage
	}
	return nil
}
