//go:build linux

package block

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/e2b-dev/infra/packages/shared/pkg/storage/header"
)

// An offset outside the file must be an error: a panic here is raised in the
// page fault handler and takes the sandbox down.
func TestCacheSlice_OutOfRange(t *testing.T) {
	t.Parallel()

	size := int64(2 * header.PageSize)
	cache, err := NewCache(size, header.PageSize, t.TempDir()+"/cache", true)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cache.Close() })

	for _, r := range [][2]int64{{size, header.PageSize}, {size + header.PageSize, header.PageSize}, {-1, header.PageSize}, {0, 0}} {
		_, err := cache.Slice(r[0], r[1])
		require.ErrorIs(t, err, BytesNotAvailableError{}, "offset %d length %d", r[0], r[1])
	}

	b, err := cache.Slice(header.PageSize, math.MaxInt64)
	require.NoError(t, err)
	require.Len(t, b, header.PageSize, "a length past the end is clamped to the file")
}

// The chunker takes "not available" as a cue to fetch. For a range past the end
// of a file whose size is not a multiple of the chunk size, that never ends.
func TestChunkerSlice_OutOfRangeFails(t *testing.T) {
	t.Parallel()

	size := int64(3 * header.PageSize)
	cache, err := NewCache(size, header.PageSize, t.TempDir()+"/cache", false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cache.Close() })

	c := &Chunker{cache: cache, metrics: newTestMetrics(t)}

	for _, off := range []int64{size, size + header.PageSize, -1} {
		_, err := c.Slice(t.Context(), off, header.PageSize, nil, nil)
		require.ErrorContains(t, err, "outside", "offset %d", off)
	}
}
