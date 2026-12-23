package orchestrator

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	analyticscollector "github.com/e2b-dev/infra/packages/api/internal/analytics_collector"
	"github.com/e2b-dev/infra/packages/api/internal/api"
	"github.com/e2b-dev/infra/packages/api/internal/orchestrator/nodemanager"
	"github.com/e2b-dev/infra/packages/api/internal/sandbox"
	"github.com/e2b-dev/infra/packages/db/pkg/testutils"
	"github.com/e2b-dev/infra/packages/db/pkg/types"
	"github.com/e2b-dev/infra/packages/shared/pkg/consts"
	"github.com/e2b-dev/infra/packages/shared/pkg/grpc/orchestrator"
	"github.com/e2b-dev/infra/packages/shared/pkg/utils"
)

// lostNodeClient answers as a node that no longer runs the sandbox.
type lostNodeClient struct {
	orchestrator.SandboxServiceClient

	mu            sync.Mutex
	killReasons   []string
	updateErrs    []error // returned in order, the last one repeats
	updateCalls   int
	pauseDeadline time.Duration
}

func (c *lostNodeClient) Delete(_ context.Context, in *orchestrator.SandboxDeleteRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killReasons = append(c.killReasons, in.GetKillReason())

	return nil, status.Errorf(codes.NotFound, "sandbox '%s' not found", in.GetSandboxId())
}

func (c *lostNodeClient) Update(_ context.Context, _ *orchestrator.SandboxUpdateRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.updateErrs[min(c.updateCalls, len(c.updateErrs)-1)]
	c.updateCalls++

	return &emptypb.Empty{}, err
}

func (c *lostNodeClient) Pause(ctx context.Context, _ *orchestrator.SandboxPauseRequest, _ ...grpc.CallOption) (*orchestrator.SandboxPauseResponse, error) {
	if deadline, ok := ctx.Deadline(); ok {
		c.pauseDeadline = time.Until(deadline)
	}

	return nil, errors.New("node gave up")
}

func (c *lostNodeClient) deletes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]string(nil), c.killReasons...)
}

func newLostNodeFixture(t *testing.T) (*Orchestrator, *lostNodeClient, sandbox.Sandbox) {
	t.Helper()

	o := newCreateSandboxTestOrchestrator(t)

	var err error
	o.analytics, err = analyticscollector.NewAnalytics("", "", false)
	require.NoError(t, err)
	o.posthogClient, err = analyticscollector.NewPosthogClient(t.Context(), "")
	require.NoError(t, err)

	client := &lostNodeClient{updateErrs: []error{status.Error(codes.NotFound, "sandbox not found")}}
	node := nodemanager.NewTestNode("node-1", api.NodeStatusReady, 0, 8)
	node.ClusterID = consts.LocalClusterID
	node.SetSandboxClient(client)
	o.registerNode(node)

	sbx := sandbox.Sandbox{
		SandboxID:         "sbx-" + uuid.NewString()[:8],
		ExecutionID:       uuid.NewString(),
		TemplateID:        "tpl-test",
		BaseTemplateID:    "base-tpl",
		TeamID:            uuid.New(),
		BuildID:           uuid.New(),
		ClusterID:         consts.LocalClusterID,
		NodeID:            "node-1",
		StartTime:         time.Now(),
		EndTime:           time.Now().Add(time.Hour),
		MaxInstanceLength: 24 * time.Hour,
		State:             sandbox.StateRunning,
	}
	require.NoError(t, o.sandboxStore.Add(t.Context(), sbx, nil))

	return o, client, sbx
}

func TestEndEndedSandbox(t *testing.T) {
	t.Parallel()

	t.Run("the listed execution is ended once", func(t *testing.T) {
		t.Parallel()
		o, client, sbx := newLostNodeFixture(t)

		// Every later sync, and every other API instance, lists it again.
		o.endEndedSandbox(t.Context(), sbx.ToNodeSandbox())
		o.endEndedSandbox(t.Context(), sbx.ToNodeSandbox())

		_, err := o.sandboxStore.Get(t.Context(), sbx.TeamID, sbx.SandboxID)
		require.ErrorIs(t, err, sandbox.ErrNotFound)
		assert.Equal(t, []string{sandbox.KillReasonEndedOnNode.String()}, client.deletes())
	})

	for name, change := range map[string]func(*sandbox.NodeSandbox){
		// The sandbox was resumed since, under the same ID.
		"another execution is left alone":           func(n *sandbox.NodeSandbox) { n.ExecutionID = uuid.NewString() },
		"a listing from another node is left alone": func(n *sandbox.NodeSandbox) { n.NodeID = "node-2" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o, client, sbx := newLostNodeFixture(t)
			listed := sbx.ToNodeSandbox()
			change(&listed)

			o.endEndedSandbox(t.Context(), listed)

			got, err := o.sandboxStore.Get(t.Context(), sbx.TeamID, sbx.SandboxID)
			require.NoError(t, err)
			assert.Equal(t, sandbox.StateRunning, got.State)
			assert.Empty(t, client.deletes())
		})
	}
}

// The record of a sandbox its node lost must not outlive the call that found
// out: connect would answer 404 and resume 409 until it expires.
func TestKeepAliveFor_EndsRecordOfLostSandbox(t *testing.T) {
	t.Parallel()

	o, _, sbx := newLostNodeFixture(t)

	_, apiErr := o.KeepAliveFor(t.Context(), sbx.TeamID, sbx.SandboxID, 2*time.Hour, false)
	require.NotNil(t, apiErr)
	require.ErrorIs(t, apiErr.Err, sandbox.ErrNotFound, "connect resumes from the snapshot on this error only")

	_, err := o.sandboxStore.Get(t.Context(), sbx.TeamID, sbx.SandboxID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

// A checkpoint takes the sandbox off its node for a moment.
func TestKeepAliveFor_KeepsRecordWhenNodeFindsSandboxAgain(t *testing.T) {
	t.Parallel()

	o, client, sbx := newLostNodeFixture(t)
	client.updateErrs = append(client.updateErrs, nil)

	_, apiErr := o.KeepAliveFor(t.Context(), sbx.TeamID, sbx.SandboxID, 2*time.Hour, false)
	require.Nil(t, apiErr)

	_, err := o.sandboxStore.Get(t.Context(), sbx.TeamID, sbx.SandboxID)
	require.NoError(t, err)
	assert.Empty(t, client.deletes())
}

// The evictor calls without a deadline; a node that never answers would hold
// its slot forever.
func TestRemoveSandbox_PauseHasDeadline(t *testing.T) {
	t.Parallel()

	o, client, sbx := newLostNodeFixture(t)
	db := testutils.SetupDatabase(t)
	sem, err := utils.NewAdjustableSemaphore(1)
	require.NoError(t, err)
	o.sqlcDB, o.snapshotUpsertSem = db.SqlcClient, sem

	paused := sbx
	paused.SandboxID = "sbx-" + uuid.NewString()[:8]
	paused.TeamID = testutils.CreateTestTeam(t, db)
	paused.BaseTemplateID = testutils.CreateTestTemplate(t, db, paused.TeamID)
	paused.BuildID = testutils.CreateTestBuild(t, t.Context(), db, paused.BaseTemplateID, string(types.BuildStatusUploaded))
	require.NoError(t, o.sandboxStore.Add(t.Context(), paused, nil))

	err = o.RemoveSandbox(context.WithoutCancel(t.Context()), paused.TeamID, paused.SandboxID, sandbox.RemoveOpts{Action: sandbox.StateActionPause})
	require.ErrorIs(t, err, ErrSandboxOperationFailed)
	assert.InDelta(t, pauseTimeout.Seconds(), client.pauseDeadline.Seconds(), 5)
}
