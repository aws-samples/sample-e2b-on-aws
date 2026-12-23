//go:build linux

package server

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/launchdarkly/go-sdk-common/v3/ldvalue"
	"github.com/launchdarkly/go-server-sdk/v7/testhelpers/ldtestdata"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/e2b-dev/infra/packages/orchestrator/pkg/sandbox"
	"github.com/e2b-dev/infra/packages/orchestrator/pkg/sandbox/network"
	"github.com/e2b-dev/infra/packages/shared/pkg/featureflags"
)

func newGuestVCPUServer(t *testing.T, limit int) *Server {
	t.Helper()

	source := ldtestdata.DataSource()
	source.Update(source.Flag(featureflags.MaxGuestVCPUsPerNode.Key()).ValueForAll(ldvalue.Int(limit)))
	flags, err := featureflags.NewClientWithDatasource(source)
	require.NoError(t, err)

	return &Server{featureFlags: flags, sandboxFactory: &sandbox.Factory{Sandboxes: sandbox.NewSandboxesMap()}}
}

// Sandboxes still starting are not in the live map yet; a burst must not pass
// together on the same free vCPUs.
func TestReserveGuestVCPUs_BurstStaysUnderLimit(t *testing.T) {
	t.Parallel()

	s := newGuestVCPUServer(t, 80)

	var granted atomic.Int64
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			if _, err := s.reserveGuestVCPUs(t.Context(), 8); err == nil {
				granted.Add(1)
			}
		})
	}
	wg.Wait()

	require.LessOrEqual(t, granted.Load(), int64(10))
	require.Positive(t, granted.Load())
}

func TestReserveGuestVCPUs_RefusalAndRelease(t *testing.T) {
	t.Parallel()

	s := newGuestVCPUServer(t, 8)

	release, err := s.reserveGuestVCPUs(t.Context(), 8)
	require.NoError(t, err)

	_, err = s.reserveGuestVCPUs(t.Context(), 1)
	// The API retries another node on this code only.
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	release()
	_, err = s.reserveGuestVCPUs(t.Context(), 8)
	require.NoError(t, err, "a refusal must not keep its reservation")
}

func TestReserveGuestVCPUs_ZeroMeansNoLimit(t *testing.T) {
	t.Parallel()

	s := newGuestVCPUServer(t, 0)

	_, err := s.reserveGuestVCPUs(t.Context(), 1_000_000)
	require.NoError(t, err)
}

// A sandbox being paused or killed is not routable any more, but its VM runs
// until the cleanup is done.
func TestReserveGuestVCPUs_CountsStoppingSandboxes(t *testing.T) {
	t.Parallel()

	s := newGuestVCPUServer(t, 8)
	slot, err := network.NewSlot("test", 1, network.Config{}, network.NoopEgressProxy{})
	require.NoError(t, err)
	sbx := &sandbox.Sandbox{
		LifecycleID: "lifecycle-1",
		Metadata: &sandbox.Metadata{
			Config:  sandbox.NewConfig(sandbox.Config{Vcpu: 8}),
			Runtime: sandbox.RuntimeMetadata{SandboxID: "sandbox-1"},
		},
		Resources: &sandbox.Resources{Slot: slot},
	}
	sandboxes := s.sandboxFactory.Sandboxes
	sandboxes.MarkRunning(t.Context(), sbx)
	require.True(t, sandboxes.MarkStopping(t.Context(), "sandbox-1", "lifecycle-1"))

	_, err = s.reserveGuestVCPUs(t.Context(), 8)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))

	sandboxes.MarkStopped(t.Context(), sbx)
	_, err = s.reserveGuestVCPUs(t.Context(), 8)
	require.NoError(t, err)
}
