package consumer

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// D-045: a PlanCatalogChanged fan-out is keyed on the event id (LLD §8.6:
// workflow ID ent-catalog-fanout:{plan_code}:{event id}), so a redelivered
// event can never start a second workflow.
func TestCatalogConsumer_Fanout_TriggerIsEventID(t *testing.T) {
	cat := &fakeCatalogSvc{}
	c := NewCatalogConsumer(nil, cat, nil, nopConsumerLogger{})
	env := makeCatalogEnv("pro")
	env.ID = "evt-plan-42"
	require.NoError(t, c.Handle(context.Background(), env))
	assert.Equal(t, []fanoutCall{{planCode: "pro", triggerID: "evt-plan-42"}}, cat.fanoutCalls)
}
