package temporal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	temporalclient "go.temporal.io/sdk/client"
	temporalmocks "go.temporal.io/sdk/mocks"

	. "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/temporal"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

var _ port.TemporalStarter = (*Starter)(nil)

// LLD §8.6 / §8.7 and §12 (D-045): catalog fan-out on ent-catalog-fanout
// (TEMPORAL_TASK_QUEUE), workflow ID ent-catalog-fanout:{plan_code}:{trigger_id};
// expiry fan-out on ent-expiry-fanout (TEMPORAL_EXPIRY_TASK_QUEUE), workflow ID
// ent-expiry-fanout:{window_end}. Both reject a duplicate ID, and an
// AlreadyStarted answer is an ack.

func lldQueues() Queues {
	return Queues{Catalog: DefaultCatalogTaskQueue, Expiry: DefaultExpiryTaskQueue}
}

func okRun() *temporalmocks.WorkflowRun {
	run := &temporalmocks.WorkflowRun{}
	run.On("GetID").Return("wf-id")
	run.On("GetRunID").Return("run-1")
	return run
}

func alreadyStarted() error {
	return serviceerror.NewWorkflowExecutionAlreadyStarted("workflow execution already started", "req-1", "run-0")
}

func TestConstants_LLDDefaults(t *testing.T) {
	assert.Equal(t, "ent-catalog-fanout", DefaultCatalogTaskQueue)
	assert.Equal(t, "ent-expiry-fanout", DefaultExpiryTaskQueue)
	assert.NotEqual(t, CatalogFanoutWorkflowType, ExpiryFanoutWorkflowType)
}

func TestQueuesFromEnv(t *testing.T) {
	none := func(string) string { return "" }
	assert.Equal(t, lldQueues(), QueuesFromEnv(none), "defaults are the LLD queue names")

	env := map[string]string{"TEMPORAL_TASK_QUEUE": "cat-q", "TEMPORAL_EXPIRY_TASK_QUEUE": "exp-q"}
	assert.Equal(t, Queues{Catalog: "cat-q", Expiry: "exp-q"}, QueuesFromEnv(func(k string) string { return env[k] }))
}

func TestStartCatalogFanout_LLDWorkflowIDQueueAndReusePolicy(t *testing.T) {
	c := &temporalmocks.Client{}
	var got temporalclient.StartWorkflowOptions
	c.On("ExecuteWorkflow", mock.Anything,
		mock.MatchedBy(func(opts temporalclient.StartWorkflowOptions) bool { got = opts; return true }),
		mock.Anything, mock.Anything).Return(okRun(), nil).Once()

	require.NoError(t, NewStarter(c, lldQueues()).StartCatalogFanout(context.Background(), "pro", "evt-123"))
	assert.Equal(t, "ent-catalog-fanout:pro:evt-123", got.ID)
	assert.Equal(t, "ent-catalog-fanout", got.TaskQueue)
	assert.Equal(t, enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, got.WorkflowIDReusePolicy)
	c.AssertExpectations(t)
}

func TestStartCatalogFanout_ConfiguredQueue(t *testing.T) {
	c := &temporalmocks.Client{}
	c.On("ExecuteWorkflow", mock.Anything,
		mock.MatchedBy(func(opts temporalclient.StartWorkflowOptions) bool {
			return opts.TaskQueue == "custom-q" && opts.ID == "ent-catalog-fanout:pro:refresh-7"
		}),
		mock.Anything, mock.Anything).Return(okRun(), nil).Once()

	s := NewStarter(c, Queues{Catalog: "custom-q", Expiry: DefaultExpiryTaskQueue})
	require.NoError(t, s.StartCatalogFanout(context.Background(), "pro", "refresh-7"))
	c.AssertExpectations(t)
}

func TestStartCatalogFanout_AlreadyStarted_IsAck(t *testing.T) {
	c := &temporalmocks.Client{}
	c.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, alreadyStarted()).Once()
	assert.NoError(t, NewStarter(c, lldQueues()).StartCatalogFanout(context.Background(), "pro", "evt-123"),
		"a redelivered trigger must not start a second workflow nor fail")
}

func TestStartCatalogFanout_EmptyTrigger_Rejected(t *testing.T) {
	c := &temporalmocks.Client{}
	err := NewStarter(c, lldQueues()).StartCatalogFanout(context.Background(), "pro", "")
	require.Error(t, err, "an empty trigger id would collide with every later fan-out for the plan")
	c.AssertNotCalled(t, "ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestStartCatalogFanout_PropagatesClientError(t *testing.T) {
	sentinel := errors.New("temporal unavailable")
	c := &temporalmocks.Client{}
	c.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, sentinel).Once()
	err := NewStarter(c, lldQueues()).StartCatalogFanout(context.Background(), "starter", "evt-1")
	assert.ErrorIs(t, err, sentinel)
}

func TestStartExpiryFanout_HourWindowIDQueueAndReusePolicy(t *testing.T) {
	c := &temporalmocks.Client{}
	var got temporalclient.StartWorkflowOptions
	c.On("ExecuteWorkflow", mock.Anything,
		mock.MatchedBy(func(opts temporalclient.StartWorkflowOptions) bool { got = opts; return true }),
		mock.Anything, mock.Anything).Return(okRun(), nil).Once()

	at := time.Date(2026, 11, 30, 10, 37, 12, 0, time.FixedZone("GST", 4*3600)) // 06:37:12 UTC
	require.NoError(t, NewStarter(c, lldQueues()).StartExpiryFanout(context.Background(), at))
	assert.Equal(t, "ent-expiry-fanout:2026-11-30T06:00:00Z", got.ID, "window_end = scheduled time truncated to the hour, UTC")
	assert.Equal(t, "ent-expiry-fanout", got.TaskQueue)
	assert.Equal(t, enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, got.WorkflowIDReusePolicy)
}

func TestStartExpiryFanout_AlreadyStarted_IsAck(t *testing.T) {
	c := &temporalmocks.Client{}
	c.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, alreadyStarted()).Once()
	assert.NoError(t, NewStarter(c, lldQueues()).StartExpiryFanout(context.Background(), time.Now()),
		"a second run in the same hour is a no-op")
}

func TestStartExpiryFanout_PropagatesClientError(t *testing.T) {
	sentinel := errors.New("temporal unavailable")
	c := &temporalmocks.Client{}
	c.On("ExecuteWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(nil, sentinel).Once()
	err := NewStarter(c, lldQueues()).StartExpiryFanout(context.Background(), time.Now())
	assert.ErrorIs(t, err, sentinel)
}
