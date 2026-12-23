//go:build linux

package sandbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A crashed sandbox stays listed on every sync for its lifetime, then goes.
func TestMapEndedItems(t *testing.T) {
	t.Parallel()

	sandboxes := NewSandboxesMap()
	sbx := testMapSandbox(t, "lifecycle-1")
	sbx.Runtime.ExecutionID = "execution-1"
	now := time.Now()

	sandboxes.AddEnded(sbx, now)

	for range 2 {
		items := sandboxes.EndedItems(now.Add(EndedLifetime - time.Second))
		require.Len(t, items, 1)
		require.Equal(t, "sandbox-1", items[0].SandboxID)
		require.Equal(t, "execution-1", items[0].ExecutionID)
	}
	require.Empty(t, sandboxes.Items(), "an ended sandbox must not be routable")
	require.Empty(t, sandboxes.EndedItems(now.Add(EndedLifetime)))
}
