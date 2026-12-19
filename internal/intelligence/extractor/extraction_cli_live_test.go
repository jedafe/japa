package extractor

// Live cli-agent extraction verification — gated behind JC_CLI_EXTRACTION_LIVE
// because it spawns a REAL subscription-backed subprocess turn (minutes-scale,
// consumes the operator's usage window). Never runs by default:
//
//	JC_CLI_EXTRACTION_LIVE=1 go test ./internal/intelligence/extractor -run TestCliExtractionLive -v
//
// Proves the chain the "extraction on subscription" question hinges on:
// factory construction through the production path, ChatWithTools mechanics,
// agent JSON conformance with the real scholarship prompt template, and the
// schema validator's acceptance of agent-produced extraction triples.

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
)

// cliGateway adapts a single provider onto the extractor's AIGateway shape —
// the category argument is irrelevant because the provider IS the whole chain.
type cliGateway struct{ p ai.Provider }

func (g cliGateway) ChatWithTools(ctx context.Context, _ string, req ai.ChatWithToolsRequest) (ai.ChatWithToolsResponse, error) {
	return g.p.ChatWithTools(ctx, req)
}

type liveSettings struct{ vals map[string]string }

func (m liveSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := m.vals[key]; ok {
		return v
	}
	return fallback
}
func (m liveSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	return fallback
}
func (m liveSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	return fallback
}
func (m liveSettings) GetBoolOr(_ context.Context, key string, fallback bool) bool {
	return fallback
}

const liveScholarshipPage = `
Chevening Scholarships 2026-2027

Chevening Scholarships enable outstanding emerging leaders from all over the
world to pursue one-year master's degrees in the UK. Applications for the
2026-2027 cycle open on 5 August 2025 and close on 4 November 2025.

The scholarship is fully funded: it covers university tuition fees, a monthly
stipend, travel costs to and from the UK, an arrival allowance, and the cost
of one visa application.

Eligibility: applicants must be citizens of a Chevening-eligible country or
territory (over 160 countries including Nigeria, Ghana, Kenya, India, and
Pakistan), hold an undergraduate degree, and have at least two years of work
experience (2,800 hours).

Award amount: approximately GBP 30,000 in total value covering the full
duration of the one-year programme.
`

func TestCliExtractionLive(t *testing.T) {
	if os.Getenv("JC_CLI_EXTRACTION_LIVE") == "" {
		t.Skip("spawns a real subscription-backed cli turn — set JC_CLI_EXTRACTION_LIVE=1 to run")
	}
	providerType := os.Getenv("JC_CLI_EXTRACTION_PROVIDER")
	if providerType == "" {
		providerType = "devincli"
	}
	ws := os.Getenv("JC_CLI_EXTRACTION_WORKSPACE")
	if ws == "" {
		ws = "/var/lib/japaconnect/agent-workspace"
	}

	ai.SetCliCliRuntime(&ai.CliCliRuntime{
		Settings: liveSettings{vals: map[string]string{
			"agent.cli.workspace_dir":        ws,
			"agent.cli.turn_timeout_seconds": "900",
		}},
	})
	defer ai.SetCliCliRuntime(nil)

	// Factory construction — the exact production path (keyless rows).
	p, err := ai.NewProviderFromConfig(ai.ProviderConfig{ProviderType: providerType, Name: "live-extraction-test"}, "")
	if err != nil {
		t.Fatalf("factory: %v", err)
	}

	schema, ok := schemas.ForEntityType("scholarship")
	if !ok {
		t.Fatal("scholarship schema must be registered")
	}

	ext := NewExtractor(
		cliGateway{p: p},
		WithTimeout(15*time.Minute),
		WithMaxRetries(1),
	)

	start := time.Now()
	result, err := ext.Extract(context.Background(), schema, "https://example.org/chevening", "html", liveScholarshipPage)
	elapsed := time.Since(start)
	t.Logf("extraction took %s", elapsed)

	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Records) == 0 {
		t.Fatal("no records extracted")
	}

	rec := result.Records[0]
	fields := 0
	withEvidence := 0
	nullEv := 0
	for name, triple := range rec {
		if name == "records" {
			continue
		}
		fields++
		if triple.Value != nil {
			if triple.Evidence != nil && *triple.Evidence != "" {
				withEvidence++
			} else {
				nullEv++
				t.Logf("field %q has value but no evidence", name)
			}
		}
	}
	t.Logf("fields: %d total, %d with evidence, %d value-without-evidence", fields, withEvidence, nullEv)
	if fields == 0 {
		t.Error("no schema fields extracted at all — JSON conformance failed")
	}
	if withEvidence == 0 {
		t.Error("no field carried evidence — the evidence-discipline contract failed")
	}
}
