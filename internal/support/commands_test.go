package support

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTransitions(t *testing.T) {
	states := []string{"open", "in_progress", "resolved", "closed"}
	for i, from := range states {
		for j, to := range states {
			require.Equal(t, j == i+1, transition(from, to), "%s to %s", from, to)
		}
	}
}
