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

func TestRetryDelayDefaultUnchanged(t *testing.T) {
	t.Parallel()

	task := asynq.NewTask("intel:extract", nil)
	got := retryDelay(0, errors.New("some ordinary failure"), task)
	want := asynq.DefaultRetryDelayFunc(0, errors.New("some ordinary failure"), task)
	// The default func includes jitter — compare within a wide band rather
	// than exactly.
	if got > 5*time.Minute {
		t.Errorf("ordinary failure should keep default seconds-scale backoff, got %v (default %v)", got, want)
	}
}
