package main

import (
	"errors"
	"testing"
)

// A failed report-only run must not push: the push replaces the job's
// Pushgateway group, and zeros would clear firing shortfall alerts.
func TestShouldPushMetrics(t *testing.T) {
	failed := errors.New("read failed")
	for _, tc := range []struct {
		job  string
		err  error
		want bool
	}{
		{"shortfall-report", nil, true},
		{"shortfall-report", failed, false},
		{"addon-expiry", failed, true}, // its deferral gauges are set even on a failed run
		{"override-expiry", nil, true},
	} {
		if got := shouldPushMetrics(tc.job, tc.err); got != tc.want {
			t.Errorf("shouldPushMetrics(%q, %v) = %v, want %v", tc.job, tc.err, got, tc.want)
		}
	}
}
