package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// Task queues and workflow IDs (LLD §8.6, §8.7, §12; D-045).
const (
	// DefaultCatalogTaskQueue is the CatalogFanoutWorkflow queue
	// (TEMPORAL_TASK_QUEUE).
	DefaultCatalogTaskQueue = "ent-catalog-fanout"
	// DefaultExpiryTaskQueue is the expiry fan-out queue
	// (TEMPORAL_EXPIRY_TASK_QUEUE), served by the same worker Deployment.
	DefaultExpiryTaskQueue = "ent-expiry-fanout"

	catalogWorkflowIDPrefix = "ent-catalog-fanout"
	expiryWorkflowIDPrefix  = "ent-expiry-fanout"
)

// Queues names the task queues the starters use and the worker polls.
type Queues struct {
	Catalog string
	Expiry  string
}

// QueuesFromEnv reads TEMPORAL_TASK_QUEUE and TEMPORAL_EXPIRY_TASK_QUEUE,
// defaulting to the LLD names. getenv is os.Getenv in the binaries.
func QueuesFromEnv(getenv func(string) string) Queues {
	q := Queues{Catalog: DefaultCatalogTaskQueue, Expiry: DefaultExpiryTaskQueue}
	if v := getenv("TEMPORAL_TASK_QUEUE"); v != "" {
		q.Catalog = v
	}
	if v := getenv("TEMPORAL_EXPIRY_TASK_QUEUE"); v != "" {
		q.Expiry = v
	}
	return q
}

// Starter implements port.TemporalStarter using the Temporal Go SDK client.
type Starter struct {
	client client.Client
	queues Queues
}

var _ port.TemporalStarter = (*Starter)(nil)

// NewStarter creates a Starter wrapping the given Temporal client.
func NewStarter(c client.Client, q Queues) *Starter {
	return &Starter{client: c, queues: q}
}

// StartCatalogFanout starts CatalogFanoutWorkflow with workflow ID
// ent-catalog-fanout:{planCode}:{triggerID} on the catalog queue. The ID is
// rejected if it was ever used, so a redelivered event or a second CronJob run
// for the same catalog version starts nothing; that AlreadyStarted answer is an
// ack (LLD §8.6). An empty triggerID is refused: it would collide with every
// later fan-out for the plan.
func (s *Starter) StartCatalogFanout(ctx context.Context, planCode, triggerID string) error {
	if triggerID == "" {
		return errors.New("catalog fanout: trigger id is required")
	}
	opts := client.StartWorkflowOptions{
		ID:                    fmt.Sprintf("%s:%s:%s", catalogWorkflowIDPrefix, planCode, triggerID),
		TaskQueue:             s.queues.Catalog,
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}
	_, err := s.client.ExecuteWorkflow(ctx, opts, CatalogFanoutWorkflow, CatalogFanoutInput{
		PlanCode: planCode,
	})
	return ackAlreadyStarted(err)
}

// StartExpiryFanout starts ExpiryFanoutWorkflow for the hour window holding
// scheduledAt: workflow ID ent-expiry-fanout:{window_end}, window_end being
// scheduledAt truncated to the hour in UTC (LLD §8.7). A retried or manual run
// in the same hour is an ack.
func (s *Starter) StartExpiryFanout(ctx context.Context, scheduledAt time.Time) error {
	windowEnd := scheduledAt.UTC().Truncate(time.Hour)
	opts := client.StartWorkflowOptions{
		ID:                    fmt.Sprintf("%s:%s", expiryWorkflowIDPrefix, windowEnd.Format(time.RFC3339)),
		TaskQueue:             s.queues.Expiry,
		WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}
	_, err := s.client.ExecuteWorkflow(ctx, opts, ExpiryFanoutWorkflow, struct{}{})
	return ackAlreadyStarted(err)
}

// ackAlreadyStarted treats "a workflow with this ID already ran or runs" as
// success: the trigger has been handled (LLD §8.6 "AlreadyStarted = ack").
func ackAlreadyStarted(err error) error {
	if err != nil && temporal.IsWorkflowExecutionAlreadyStartedError(err) {
		return nil
	}
	return err
}
