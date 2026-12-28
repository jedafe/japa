package worker

// enqueuer_retry_test.go — regression coverage for the §11 retry-governance
// amendments (2026-12-27). Two contracts:
//
//  1. Every task type inherits the platform ceiling MaxRetry(6) — asynq's
//     library default of 25 must never reach a production task.
//  2. Metered-generation tasks are capped at MaxRetry(2) with a 30-minute
//     timeout, because their retries re-run billable provider generation
//     and persistent failure modes are quasi-deterministic.

import (
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

// retryAndTimeout extracts the effective MaxRetry/Timeout a task type would
// enqueue with, applying the option slice in asynq's last-write-wins order.
func retryAndTimeout(opts []asynq.Option) (int, time.Duration) {
	retry := -1
	timeout := time.Duration(0)

	for _, o := range opts {
		type valuer interface{ Value() interface{} }

		opt, ok := o.(interface {
			Type() asynq.OptionType
		})
		if !ok {
			continue
		}

		v, _ := o.(valuer)

		switch opt.Type() {
		case asynq.MaxRetryOpt:
			if v != nil {
				retry, _ = v.Value().(int)
			}
		case asynq.TimeoutOpt:
			if v != nil {
				timeout, _ = v.Value().(time.Duration)
			}
		}
	}

	return retry, timeout
}

func TestTaskDefaultsPlatformRetryCeiling(t *testing.T) {
	t.Parallel()

	// Uncased types from every tier must inherit exactly the spec'd ceiling.
	for _, taskType := range []string{
		TypeNotificationDispatchBatch,
		TypeEngagementCountUpdate,
		TypeMediaCleanupDeleted,
		TypeContentFanOutToFeeds,
	} {
		retry, _ := retryAndTimeout(TaskOpts(taskType))
		if retry != 6 {
			t.Errorf("%s: MaxRetry = %d, want platform ceiling 6 — asynq's 25 must never reach production tasks", taskType, retry)
		}
	}
}

func TestTaskDefaultsExplicitCasesOverrideCeiling(t *testing.T) {
	t.Parallel()

	// Deliberate per-task postures must survive the ceiling — the ceiling is
	// a default, not a cap on considered exceptions.
	cases := map[string]int{
		TypeEmailSend:                 10,
		TypeWebhookDelivery:           15,
		TypeAssessmentScoreSubmission: 5,
	}

	for taskType, want := range cases {
		retry, _ := retryAndTimeout(TaskOpts(taskType))
		if retry != want {
			t.Errorf("%s: MaxRetry = %d, want explicit case %d", taskType, retry, want)
		}
	}
}

func TestTaskDefaultsMeteredGenerationBounded(t *testing.T) {
	t.Parallel()

	metered := []string{
		TypeContentGenerateDraft,
		TypeContentRegenerateFromSource,
		TypeContentRecompose,
		TypeWikiRefreshPage,
		TypeIntelPromote,
		TypePersonaRunActivity,
		TypePersonaDispatchAction,
		TypeAITaskProcessing,
		TypeDocsGeneratePage,
		TypeToolGenerateDraft,
		TypeSopGenerate,
		TypeCvFormatProcess,
		TypeVideoGenerateSummary,
	}

	for _, taskType := range metered {
		retry, timeout := retryAndTimeout(TaskOpts(taskType))
		if retry != 2 {
			t.Errorf("%s: MaxRetry = %d, want 2 — retries re-run billable generation", taskType, retry)
		}

		if timeout != 30*time.Minute {
			t.Errorf("%s: Timeout = %s, want 30m worker-slot bound", taskType, timeout)
		}
	}
}
