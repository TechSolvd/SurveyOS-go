package vault

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/TechSolvd/SurveyOS-go/internal/screening"
	"github.com/TechSolvd/SurveyOS-go/internal/storage"
	"github.com/stretchr/testify/require"
)

type scanSource struct {
	storage.Store
	data []byte
	err  error
}

func (s scanSource) Get(ctx context.Context, key string, limit int64) ([]byte, error) {
	if key != "object" || limit != 5 {
		return nil, errors.New("wrong object or size")
	}
	return s.data, s.err
}

func TestQuarantineVerdict(t *testing.T) {
	data := []byte("clean")
	sum := sha256.Sum256(data)
	job := scanJob{key: "object", size: 5, digest: sum[:]}
	canary := errors.New("secret canary")
	for _, tc := range []struct {
		name             string
		bytes            []byte
		readErr, scanErr error
		calls            int
		want             scanVerdict
	}{
		{"missing", nil, canary, nil, 0, scanVerdict{"quarantine", "failed", "storage_unavailable"}},
		{"short", data[:4], nil, nil, 0, scanVerdict{"quarantine", "failed", "integrity_failure"}},
		{"corrupt", []byte("other"), nil, nil, 0, scanVerdict{"quarantine", "failed", "integrity_failure"}},
		{"timeout", data, nil, context.DeadlineExceeded, 1, scanVerdict{"quarantine", "failed", "scanner_unavailable"}},
		{"unknown", data, nil, canary, 1, scanVerdict{"quarantine", "failed", "scanner_unavailable"}},
		{"malware", data, nil, screening.ErrInfected, 1, scanVerdict{"rejected", "rejected", "malware"}},
		{"clean", data, nil, nil, 1, scanVerdict{"ready", "success", "clean"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			result := job.examine(t.Context(), scanSource{data: tc.bytes, err: tc.readErr}, func(_ context.Context, got []byte) error {
				called++
				require.Equal(t, data, got)
				return tc.scanErr
			})
			require.Equal(t, tc.calls, called)
			require.Equal(t, tc.want, result)
		})
	}
}

func TestScanRetryDelay(t *testing.T) {
	for attempt, seconds := range map[int32]int{1: 5, 2: 10, 6: 160, 7: 300, 1 << 30: 300} {
		require.Equal(t, seconds, scanDelay(attempt))
	}
}
