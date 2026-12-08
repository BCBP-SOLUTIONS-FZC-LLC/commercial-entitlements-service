package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// D-045: the CronJob's fan-out trigger is refresh-{catalog_record_version}
// (LLD §8.6), so an unchanged plan maps to the same workflow ID every run.
func TestCatalogRefreshTrigger(t *testing.T) {
	assert.Equal(t, "refresh-7", catalogRefreshTrigger(&domain.Plan{Code: "pro", RecordVersion: 7}))
	assert.Equal(t, catalogRefreshTrigger(&domain.Plan{RecordVersion: 7}), catalogRefreshTrigger(&domain.Plan{RecordVersion: 7}))
	assert.NotEqual(t, catalogRefreshTrigger(&domain.Plan{RecordVersion: 7}), catalogRefreshTrigger(&domain.Plan{RecordVersion: 8}))
}
