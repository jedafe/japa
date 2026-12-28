package worker

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestRetryDelayCliBusyBacksOff(t *testing.T) {
	t.Parallel()

	// Cli-agent saturation is transient but minute-scale: gauge slots are
	// held by long extraction/generation turns, so the default seconds-scale
	// backoff guarantees the retry collides with the same still-running
	// turns. The busy failure must back off on the order of one turn slot.
	busy := fmt.Errorf("task:intel:extract: %w", errors.New("ai: cli agent busy: devin — 1 turns already running (cap 1); retry shortly"))
	task := asynq.NewTask("intel:extract", nil)

	got := retryDelay(0, busy, task)
	if got != 2*time.Minute {
		t.Errorf("expected 2m backoff for cli-busy, got %v", got)
	}
}

func TestRetryDelayRateLimitedUnchanged(t *testing.T) {
	t.Parallel()

	task := asynq.NewTask("intel:fetch_channel", nil)
	got := retryDelay(0, fmt.Errorf("wrap: %w", ErrUpstreamRateLimited), task)
	if got != 10*time.Minute {
		t.Errorf("expected 10m backoff for rate-limited, got %v", got)
	}
}

func TestRetryDelayFollowsSpecSchedule(t *testing.T) {
	t.Parallel()

	// Section 11 backoff schedule: 1min → 5min → 20min → 1hr → 4hr → 24hr.
	// Jitter is ±20%, so assert each delay lands within a band around the
	// spec'd base rather than exact equality.
	expected := []time.Duration{
		1 * time.Minute,
		5 * time.Minute,
		20 * time.Minute,
		1 * time.Hour,
		4 * time.Hour,
		24 * time.Hour,
	}

	for n, base := range expected {
		got := retryDelay(n, errors.New("some ordinary failure"), asynq.NewTask("intel:extract", nil))
		lo := time.Duration(float64(base) * 0.75)
		hi := time.Duration(float64(base) * 1.25)

		if got < lo || got > hi {
			t.Errorf("retry %d: delay %v outside ±20%% band of spec base %v", n, got, base)
		}
	}

	// Beyond the schedule the tail clamps at 24hr (±10% jitter) — never
	// asynq's unbounded exponential growth.
	if got := retryDelay(9, errors.New("boom"), asynq.NewTask("intel:extract", nil)); got > 27*time.Hour {
		t.Errorf("deep-retry delay %v must clamp near 24hr", got)
	}
}
