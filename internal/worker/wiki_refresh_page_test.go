package worker

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

const (
	testSpaceSlug = "nigeria"
	testPageSlug  = "lagos"
	keySpaceSlug  = "space_slug"
)

type fakeRefreshProcessor struct {
	calls     int
	spaceSlug string
	pageSlug  string
	direction string
	actorID   string
	err       error
}

func (f *fakeRefreshProcessor) RefreshPage(_ context.Context, spaceSlug, pageSlug, direction, actorUserID string) error {
	f.calls++
	f.spaceSlug = spaceSlug
	f.pageSlug = pageSlug
	f.direction = direction
	f.actorID = actorUserID

	return f.err
}

func refreshPageTask(t *testing.T, payload map[string]string) *asynq.Task {
	t.Helper()

	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	return asynq.NewTask(TypeWikiRefreshPage, raw)
}

func TestWikiRefreshPage_ValidPayloadDelegates(t *testing.T) {
	fake := &fakeRefreshProcessor{}
	RegisterWikiRefreshProcessor(fake)

	defer RegisterWikiRefreshProcessor(nil)

	actor := uuid.New().String()
	task := refreshPageTask(t, map[string]string{
		keySpaceSlug:    testSpaceSlug,
		"page_slug":     testPageSlug,
		"direction":     "refresh cost figures",
		"actor_user_id": actor,
	})

	if err := HandleWikiRefreshPage(t.Context(), task); err != nil {
		t.Fatalf("HandleWikiRefreshPage: %v", err)
	}

	if fake.calls != 1 {
		t.Fatalf("expected one delegation, got %d", fake.calls)
	}

	if fake.spaceSlug != testSpaceSlug || fake.pageSlug != testPageSlug {
		t.Fatalf("wrong targeting: %s/%s", fake.spaceSlug, fake.pageSlug)
	}

	if fake.direction != "refresh cost figures" {
		t.Fatalf("direction not propagated: %q", fake.direction)
	}

	if fake.actorID != actor {
		t.Fatalf("actor not propagated: %q", fake.actorID)
	}
}

func TestWikiRefreshPage_MissingSlugsRejected(t *testing.T) {
	fake := &fakeRefreshProcessor{}
	RegisterWikiRefreshProcessor(fake)

	defer RegisterWikiRefreshProcessor(nil)

	task := refreshPageTask(t, map[string]string{keySpaceSlug: testSpaceSlug})
	if err := HandleWikiRefreshPage(t.Context(), task); err == nil {
		t.Fatal("missing page_slug must error so asynq does not retry a permanently-invalid payload pointlessly")
	}

	if fake.calls != 0 {
		t.Fatal("invalid payload must never reach the processor")
	}
}

func TestWikiRefreshPage_ProcessorErrorPropagates(t *testing.T) {
	fake := &fakeRefreshProcessor{err: errors.New("composition failed")}
	RegisterWikiRefreshProcessor(fake)

	defer RegisterWikiRefreshProcessor(nil)

	task := refreshPageTask(t, map[string]string{
		keySpaceSlug:    testSpaceSlug,
		"page_slug":     testPageSlug,
		"actor_user_id": uuid.New().String(),
	})

	if err := HandleWikiRefreshPage(t.Context(), task); err == nil {
		t.Fatal("processor errors must propagate so asynq retries the page")
	}
}

func TestWikiRefreshPage_NilProcessorSkips(t *testing.T) {
	RegisterWikiRefreshProcessor(nil)

	task := refreshPageTask(t, map[string]string{
		keySpaceSlug:    testSpaceSlug,
		"page_slug":     testPageSlug,
		"actor_user_id": uuid.New().String(),
	})

	if err := HandleWikiRefreshPage(t.Context(), task); err != nil {
		t.Fatalf("unwired processor must skip cleanly, got: %v", err)
	}
}
