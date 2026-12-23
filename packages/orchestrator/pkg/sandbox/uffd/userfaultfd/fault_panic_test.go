//go:build linux

package userfaultfd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/e2b-dev/infra/packages/orchestrator/pkg/sandbox/block"
	"github.com/e2b-dev/infra/packages/shared/pkg/logger"
	"github.com/e2b-dev/infra/packages/shared/pkg/storage/header"
)

type panickingReader struct{}

func (panickingReader) ReadAt(context.Context, []byte, int64) (int, error) {
	panic("source closed")
}

// A panic while serving a page leaves the faulting guest thread blocked, so it
// must end the sandbox like a failed read does. Without that, the VMM thread
// never answers the next pause.
func TestFaultPage_PanicSignalsFailure(t *testing.T) {
	t.Parallel()

	u := &Userfaultfd{pageSize: header.PageSize, logger: logger.NewNopLogger()}

	var signalled int
	outcome, err := u.faultPage(t.Context(), 0, 0, block.Read, panickingReader{}, func() error {
		signalled++

		return nil
	})

	require.ErrorContains(t, err, "source closed")
	require.Equal(t, faultDiscarded, outcome)
	require.Equal(t, 1, signalled)
}
