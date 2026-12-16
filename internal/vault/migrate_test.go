package vault

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type migrationStore struct {
	data                        []byte
	unavailable, denied, public bool
	writes                      int
}

func (s *migrationStore) Probe(context.Context) error {
	if s.public {
		return errors.New("anonymous access")
	}
	return nil
}

func (s *migrationStore) Put(_ context.Context, _ string, data []byte) error {
	s.writes++
	if s.denied || s.data != nil {
		return errors.New("private provider details")
	}
	s.data = data
	return nil
}

func (s *migrationStore) Get(context.Context, string, int64) ([]byte, error) {
	if s.unavailable || s.data == nil {
		return nil, errors.New("private provider details")
	}
	return s.data, nil
}

func TestVerifiedMigration(t *testing.T) {
	payload := []byte("version")
	digest := sha256.Sum256(payload)
	m := migration{key: "unique", digest: digest[:], size: int64(len(payload))}
	for _, tc := range []struct {
		name        string
		source      []byte
		destination migrationStore
		reason      string
		writes      int
	}{
		{"copy", payload, migrationStore{}, "", 1},
		{"crash after write", payload, migrationStore{data: payload}, "", 1},
		{"privacy drift", payload, migrationStore{data: payload, public: true}, "privacy_check_failed", 1},
		{"source missing", nil, migrationStore{}, "source_unavailable", 0},
		{"source digest", []byte("changed"), migrationStore{}, "source_integrity", 0},
		{"write denied", payload, migrationStore{denied: true}, "write_failed", 1},
		{"read interrupted", payload, migrationStore{unavailable: true}, "verification_failed", 1},
		{"destination size", payload, migrationStore{data: payload[:5]}, "destination_integrity", 1},
		{"destination digest", payload, migrationStore{data: []byte("changed")}, "destination_integrity", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := migrationStore{data: tc.source}
			dst := tc.destination
			require.Equal(t, tc.reason, m.copyVerified(t.Context(), &src, &dst))
			require.Equal(t, tc.writes, dst.writes)
			require.Zero(t, src.writes)
			require.Equal(t, tc.source, src.data)
			if tc.reason == "" {
				require.Equal(t, payload, dst.data)
			}
		})
	}
	// Length participates independently in the integrity check.
	m.size++
	require.False(t, m.matches(payload))
}
