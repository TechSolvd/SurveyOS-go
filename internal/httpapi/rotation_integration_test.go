//go:build integration

package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TechSolvd/SurveyOS-go/internal/access"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/TechSolvd/SurveyOS-go/internal/vault"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Use a real private local bucket with synthetic S3 credentials. Different
// opens expose which complete credential pair authenticated that operation.
type rotationStore struct {
	storage.Store
	generation            string
	probeStarted, release chan struct{}
}

func (s rotationStore) Probe(ctx context.Context) error {
	switch s.generation {
	case "denied":
		return errors.New("provider rejected canary-secret-denied")
	case "timeout":
		return context.DeadlineExceeded
	case "delayed":
		close(s.probeStarted)
		select {
		case <-s.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.Store.Probe(ctx)
}

func TestVaultCredentialRotation(t *testing.T) {
	f := newVaultFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	f.service.Adapter = func(c storage.Config) (storage.Store, error) {
		if _, err := storage.Open(c); err != nil {
			return nil, err
		} // validate without networking
		generation := strings.TrimPrefix(c.AccessKey, "canary-id-")
		if generation == c.AccessKey || c.SecretKey != "canary-secret-"+generation {
			return nil, errors.New("mixed credentials")
		}
		local, err := storage.Open(storage.Config{Kind: "local", Bucket: c.Bucket})
		return rotationStore{local, generation, started, release}, err
	}
	master := base64.StdEncoding.EncodeToString(make([]byte, 32))
	t.Setenv("SURVEYOS_STORAGE_KEY", master)
	id := f.change(vault.Command{Action: "create", Kind: "s3", Name: "Rotation", Endpoint: "https://storage.example.invalid", Bucket: "private", Region: "auto", AccessKey: "canary-id-first", SecretKey: "canary-secret-first"})
	f.change(vault.Command{Action: "probe", ID: id})
	f.change(vault.Command{Action: "enable", ID: id})
	rotate := func(generation string, version int64, key string) (vault.Result, error) {
		return f.service.Change(ctx, f.hash, vault.Command{Action: "rotate", ID: id, AccessKey: "canary-id-" + generation, SecretKey: "canary-secret-" + generation}, version, key, uuid.NewString())
	}
	open := func(want string) storage.Store {
		t.Helper()
		store, err := f.service.Open(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, store.(rotationStore).generation)
		return store
	}
	payload := []byte("protected")
	require.NoError(t, open("first").Put(ctx, "old", payload))

	t.Setenv("SURVEYOS_STORAGE_KEY", "")
	_, err := f.service.Open(ctx, id)
	require.ErrorIs(t, err, access.ErrUnavailable)
	_, err = rotate("second", f.version, uuid.NewString())
	require.ErrorIs(t, err, access.ErrUnavailable)
	t.Setenv("SURVEYOS_STORAGE_KEY", master)
	for _, generation := range []string{"denied", "timeout"} {
		_, err = rotate(generation, f.version, uuid.NewString())
		require.ErrorIs(t, err, access.ErrUnavailable)
		require.NotContains(t, err.Error(), "canary-")
		require.Equal(t, "healthy", f.status().Backends[0].Health)
		open("first")
	}

	// A probe with the old precondition remains in flight across another
	// successful rotation. It must not hold locks or overwrite the winner.
	before := f.version
	done := make(chan error, 1)
	go func() {
		_, err := rotate("delayed", before, uuid.NewString())
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("probe exited early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	prior := open("first")
	data, err := prior.Get(ctx, "old", int64(len(payload)))
	require.NoError(t, err)
	require.Equal(t, payload, data)
	require.NoError(t, prior.Put(ctx, "during", payload))
	key := uuid.NewString()
	committed, err := rotate("second", before, key)
	require.NoError(t, err)
	close(release)
	require.ErrorIs(t, <-done, access.ErrStale)
	f.version++
	replay, err := rotate("second", before, key)
	require.NoError(t, err)
	require.Equal(t, committed, replay)
	_, err = rotate("other", before, key)
	require.ErrorIs(t, err, access.ErrConflict)
	current := open("second")
	for _, object := range []string{"old", "during"} {
		data, err := current.Get(ctx, object, int64(len(payload)))
		require.NoError(t, err)
		require.Equal(t, payload, data)
	}
	state := f.status()
	require.True(t, state.Backends[0].Primary)
	wire, err := json.Marshal([]any{state, committed})
	require.NoError(t, err)
	require.NotContains(t, string(wire), "canary-")
	f.check("SELECT count(*)=1 FROM audit_events WHERE action='storage.rotate' AND outcome='success'")
	f.check("SELECT bool_and(row_to_json(a)::text NOT LIKE '%canary-%') FROM audit_events a")
	f.check("SELECT bool_and(row_to_json(r)::text NOT LIKE '%canary-%') FROM command_receipts r")
	f.check("SELECT position('canary-'::bytea in credentials)=0 FROM storage_backends")
}
