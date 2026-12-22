package server

// agent_studio_spec_grounding_test.go — verification requirement 2 of spec
// 2026-12-22-spec-grounded-generation.md: the elevation gate. Users without
// agent.spec_search compose ungrounded even when every other gate passes;
// holders compose grounded; machine postures (invalid/zero user) never
// ground.
//
// Ref: japaconnect-engineering/specs/2026-12-22-spec-grounded-generation.md

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/promoter"
	"github.com/jedafe/japa/internal/studio"
)

// groundingFakeGateway scripts the composition turn response.
type groundingFakeGateway struct {
	response string
}

func (f *groundingFakeGateway) ChatWithTools(_ context.Context, _ string, _ ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	return ai.ChatWithToolsResponse{Content: f.response}, nil
}

// groundingFakeRetriever records whether privileged retrieval ran.
type groundingFakeRetriever struct {
	called bool
}

func (f *groundingFakeRetriever) RetrieveSpecs(_ context.Context, _ string, _ int32) ([]promoter.SpecChunk, error) {
	f.called = true

	return []promoter.SpecChunk{
		{Path: "sections/75-ai-content-studio.md", Text: "Studio generation pipeline detail.", Similarity: 0.7},
	}, nil
}

// groundingFakeBotChecker scripts the is_bot lookup.
type groundingFakeBotChecker struct {
	bot bool
	err error
}

func (f *groundingFakeBotChecker) GetUserIsBot(_ context.Context, _ pgtype.UUID) (bool, error) {
	return f.bot, f.err
}

// groundingTestBody passes a minimal composition parse: enough words for the
// test resolver's tiny floor, no outline requirement.
func groundingTestBody() string {
	return "# Platform Guide\n\n" + strings.Repeat(
		"The pipeline composes reader-facing drafts through one synthesis turn with validated links and grounded facts. ", 8)
}

// newGroundingTestComposer wires a composer whose capability and relevance
// gates always pass — the test isolates the elevation gate as the only
// variable.
func newGroundingTestComposer(retriever *groundingFakeRetriever) *promoter.GuideComposer {
	return promoter.NewGuideComposer(
		&groundingFakeGateway{response: groundingTestBody()},
		time.Minute,
		promoter.WithComposerSpecRetriever(retriever),
		promoter.WithComposerSpecGroundingResolver(func(context.Context) promoter.SpecGroundingConfig {
			return promoter.SpecGroundingConfig{Enabled: true, TopK: 6, MinSimilarity: 0.35, MaxTokens: 2400}
		}),
		promoter.WithComposerMinWordsResolver(func(context.Context, string) int { return 10 }),
	)
}

func groundingJob(createdBy pgtype.UUID) studio.Job {
	return studio.Job{
		ContentType: "guide",
		TopicPrompt: "How the JapaConnect studio pipeline works",
		CreatedBy:   createdBy,
	}
}

func TestStudioGenerateBody_ElevatedUserComposesGrounded(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000051")
	retriever := &groundingFakeRetriever{}

	a := &studioDraftProcessorAdapter{
		composer: newGroundingTestComposer(retriever),
		perms:    &stubBypassChecker{granted: map[string]bool{"agent.spec_search": true}},
		userBots: &groundingFakeBotChecker{bot: false},
	}

	_, _, err := a.studioGenerateBody(context.Background(), groundingJob(userID), gen.GetAIPersonaByIDRow{}, studioIntelContext{}, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if !retriever.called {
		t.Error("elevated user (agent.spec_search holder) must compose grounded when all other gates pass")
	}
}

func TestStudioGenerateBody_UnelevatedUserComposesUngrounded(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000052")
	retriever := &groundingFakeRetriever{}

	a := &studioDraftProcessorAdapter{
		composer: newGroundingTestComposer(retriever),
		perms:    &stubBypassChecker{granted: map[string]bool{}}, // no nodes
		userBots: &groundingFakeBotChecker{bot: false},
	}

	_, _, err := a.studioGenerateBody(context.Background(), groundingJob(userID), gen.GetAIPersonaByIDRow{}, studioIntelContext{}, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if retriever.called {
		t.Error("user without agent.spec_search must compose ungrounded even when capability+relevance gates pass")
	}
}

func TestStudioGenerateBody_MachineActorNeverGrounds(t *testing.T) {
	t.Parallel()

	retriever := &groundingFakeRetriever{}

	a := &studioDraftProcessorAdapter{
		composer: newGroundingTestComposer(retriever),
		perms:    &stubBypassChecker{granted: map[string]bool{"agent.spec_search": true}},
		userBots: &groundingFakeBotChecker{bot: false},
	}

	// Zero CreatedBy is the machine/system posture — intel promotion never
	// even reaches this path, but the gate must hold regardless.
	_, _, err := a.studioGenerateBody(context.Background(), groundingJob(pgtype.UUID{}), gen.GetAIPersonaByIDRow{}, studioIntelContext{}, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if retriever.called {
		t.Error("invalid/zero requesting user must never compose grounded")
	}
}

func TestSpecGroundingElevatedNilPermsFailsClosed(t *testing.T) {
	t.Parallel()

	a := &studioDraftProcessorAdapter{} // no perms wired — emergency posture

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000053")
	if a.specGroundingElevated(context.Background(), userID) {
		t.Error("nil permission checker must fail closed")
	}
}

func TestStudioGenerateBody_BotCreatorNeverGrounds(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000054")
	retriever := &groundingFakeRetriever{}

	a := &studioDraftProcessorAdapter{
		composer: newGroundingTestComposer(retriever),
		perms:    &stubBypassChecker{granted: map[string]bool{"agent.spec_search": true}},
		userBots: &groundingFakeBotChecker{bot: true}, // persona backing account
	}

	_, _, err := a.studioGenerateBody(context.Background(), groundingJob(userID), gen.GetAIPersonaByIDRow{}, studioIntelContext{}, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if retriever.called {
		t.Error("bot-owned jobs must never compose grounded — autonomous composition is machine pipeline work whatever roles the bot carries")
	}
}

func TestStudioGenerateBody_BotCheckErrorFailsClosed(t *testing.T) {
	t.Parallel()

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000055")
	retriever := &groundingFakeRetriever{}

	a := &studioDraftProcessorAdapter{
		composer: newGroundingTestComposer(retriever),
		perms:    &stubBypassChecker{granted: map[string]bool{"agent.spec_search": true}},
		userBots: &groundingFakeBotChecker{err: errors.New("db unreachable")},
	}

	_, _, err := a.studioGenerateBody(context.Background(), groundingJob(userID), gen.GetAIPersonaByIDRow{}, studioIntelContext{}, "")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	if retriever.called {
		t.Error("a failed bot check must fail closed — unverifiable identity is not elevation")
	}
}

func TestSpecGroundingElevatedNilBotCheckerFailsClosed(t *testing.T) {
	t.Parallel()

	a := &studioDraftProcessorAdapter{
		perms: &stubBypassChecker{granted: map[string]bool{"agent.spec_search": true}},
		// no userBots — the machine-identity question is unanswerable
	}

	userID := mustUUIDSrv(t, "00000000-0000-0000-0000-000000000056")
	if a.specGroundingElevated(context.Background(), userID) {
		t.Error("missing bot checker must fail closed")
	}
}
