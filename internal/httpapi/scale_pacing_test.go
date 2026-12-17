package httpapi

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The final request has one slot to finish. Sleeping out the remainder is
// permitted, but a slow run must never extend its window to meet the mix.
func scaleRemaining(count int, elapsed time.Duration) (time.Duration, error) {
	window := time.Duration(count) * time.Second / 3
	if elapsed > window {
		return 0, fmt.Errorf("load phase exceeded %s request window by %s", window, elapsed-window)
	}
	return window - elapsed, nil
}

func TestScalePacing(t *testing.T) {
	// One employee receives four dashboard responses per time response.
	// Even below both latency limits, serial requests can miss the rate.
	slow := 180 * (4*400*time.Millisecond + 800*time.Millisecond)
	_, err := scaleRemaining(900, slow)
	require.ErrorContains(t, err, "exceeded")
	wait, err := scaleRemaining(900, 5*time.Minute-100*time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, 100*time.Millisecond, wait)
	wait, err = scaleRemaining(180, time.Minute)
	require.NoError(t, err)
	require.Zero(t, wait)
}
