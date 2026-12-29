package dispatch

import (
	"testing"
	"time"
)

func TestAverage(t *testing.T) {
	tests := []struct {
		name   string
		counts Counts
		want   int
		ok     bool
	}{
		{"finished", Counts{Sent: 1195, Failed: 5, Took: 13390 * time.Millisecond}, 89, true},
		{"exactly a second", Counts{Sent: 90, Took: time.Second}, 90, true},
		{"too short", Counts{Sent: 2, Took: 999 * time.Millisecond}, 0, false},
		{"still sending", Counts{Queued: 1, Sent: 900, Took: 10 * time.Second}, 0, false},
		{"nothing arrived", Counts{Failed: 9, Took: 2 * time.Second}, 0, true},
		{"nothing tried", Counts{SkippedConsent: 3}, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got, ok := test.counts.Average(); got != test.want || ok != test.ok {
				t.Errorf("got %d, %v, want %d, %v", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestFinished(t *testing.T) {
	for _, test := range []struct {
		progress Progress
		want     bool
	}{
		{Progress{SMS: Counts{Sent: 1}, Email: Counts{SkippedAddress: 1}}, true},
		{Progress{SMS: Counts{Sent: 1, Queued: 1}, Email: Counts{Sent: 1}}, false},
		{Progress{SMS: Counts{Sent: 1}, Email: Counts{Queued: 1}}, false},
	} {
		if got := test.progress.Finished(); got != test.want {
			t.Errorf("%+v: got %v", test.progress, got)
		}
	}
}
