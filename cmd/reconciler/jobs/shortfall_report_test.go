package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// backlogRepo records the BacklogStats arguments; other methods are unused.
type backlogRepo struct {
	port.ShortfallRepository
	stats                      domain.ShortfallStats
	err                        error
	overdueBefore, periodStart time.Time
}

func (r *backlogRepo) BacklogStats(_ context.Context, overdueBefore, periodStart time.Time) (domain.ShortfallStats, error) {
	r.overdueBefore, r.periodStart = overdueBefore, periodStart
	return r.stats, r.err
}

func TestShortfallReport_ReadsBacklogWithReviewWindowAndPeriod(t *testing.T) {
	repo := &backlogRepo{stats: domain.ShortfallStats{Open: 2, Overdue: 1}}
	jctx := &Context{Shortfalls: repo, ShortfallReviewDays: 10, Logger: port.NewSlogStyleLogger(port.NopLogger{})}

	res, err := ShortfallReport(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, Result{Attempted: 1, Succeeded: 1}, res)

	now := time.Now().UTC()
	assert.WithinDuration(t, now.AddDate(0, 0, -10), repo.overdueBefore, time.Minute)
	assert.Equal(t, time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), repo.periodStart)
}

func TestShortfallReport_DefaultReviewDays(t *testing.T) {
	repo := &backlogRepo{}
	jctx := &Context{Shortfalls: repo, Logger: port.NewSlogStyleLogger(port.NopLogger{})}
	_, err := ShortfallReport(context.Background(), jctx)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().UTC().AddDate(0, 0, -DefaultShortfallReviewDays), repo.overdueBefore, time.Minute)
}

func TestShortfallReport_ReadFailureFailsTheRun(t *testing.T) {
	jctx := &Context{Shortfalls: &backlogRepo{err: errJobStorage}, Logger: port.NewSlogStyleLogger(port.NopLogger{})}
	res, err := ShortfallReport(context.Background(), jctx)
	require.ErrorIs(t, err, errJobStorage)
	assert.Equal(t, Result{Attempted: 1, Failed: 1}, res)

	_, err = ShortfallReport(context.Background(), &Context{Logger: port.NewSlogStyleLogger(port.NopLogger{})})
	require.Error(t, err, "no repository wired")
}
