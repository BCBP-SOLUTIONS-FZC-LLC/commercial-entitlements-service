package main

import (
	"testing"
	"time"
)

func TestMigrateTimeout(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want time.Duration
		err  bool
	}{
		{"", 0, false},
		{"  ", 0, false},
		{"10m", 10 * time.Minute, false},
		{"90s", 90 * time.Second, false},
		{"ten", 0, true},
		{"-1m", 0, true},
	} {
		got, err := migrateTimeout(tc.in)
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("migrateTimeout(%q) = %v, %v; want %v, err %v", tc.in, got, err, tc.want, tc.err)
		}
	}
}
