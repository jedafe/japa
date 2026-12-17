package worker

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/dedup"
	"github.com/jedafe/japa/internal/intelligence/relevance"
	"github.com/jedafe/japa/internal/intelligence/sources"
	"github.com/jedafe/japa/internal/intelligence/stores"
)

// ---------------------------------------------------------------------------
// Fakes
// ---------------------------------------------------------------------------

// relevanceTestSettings is a full settingsReader fake — the curate test's
// fakeSettingsReader only maps ints, while the relevance gate also reads
// float thresholds, the classifier toggle, and the category map JSON.
type relevanceTestSettings struct {
	ints    map[string]int
	floats  map[string]float64
	strings map[string]string
	bools   map[string]bool
}

func (f relevanceTestSettings) GetIntOr(_ context.Context, key string, fallback int) int {
	if v, ok := f.ints[key]; ok {
		return v
	}

	return fallback
}

func (f relevanceTestSettings) GetFloatOr(_ context.Context, key string, fallback float64) float64 {
	if v, ok := f.floats[key]; ok {
		return v
	}

	return fallback
}

func (f relevanceTestSettings) GetStringOr(_ context.Context, key, fallback string) string {
	if v, ok := f.strings[key]; ok {
		return v
	}

	return fallback
}

func (f relevanceTestSettings) GetBoolOr(_ context.Context, key string, fallback bool) bool {
	if v, ok := f.bools[key]; ok {
		return v
	}

	return fallback
}

// fakeRelevanceClassifier satisfies relevance.Classifier for gate wiring
// tests.
type fakeRelevanceClassifier struct {
	calls   int
	onTopic bool
	err     error
}

func (f *fakeRelevanceClassifier) Classify(_ context.Context, _ relevance.ItemInput, _ []string) (bool, error) {
	f.calls++

	return f.onTopic, f.err
}

// fakeIntelExtractor satisfies intelExtractorPort for extract-path tests.
type fakeIntelExtractor struct {
	results []IntelExtractResult
	err     error
	calls   int
}

func (f *fakeIntelExtractor) Extract(_ context.Context, _, _, _, _ string) ([]IntelExtractResult, error) {
	f.calls++

	return f.results, f.err
}

func (f *fakeIntelExtractor) SupportsPrompt(_ string) bool { return true }

// setRelevanceGate installs a gate func (or nil) and restores the prior
// one on cleanup.
func setRelevanceGate(t *testing.T, fn func(ctx context.Context, item relevance.ItemInput, ch sources.Channel, mapTopics []string) (relevance.Verdict, error)) {
	t.Helper()

	old := intelRelevanceGate
	intelRelevanceGate = fn

	t.Cleanup(func() { intelRelevanceGate = old })
}

// ---------------------------------------------------------------------------
// Pure helpers
// ---------------------------------------------------------------------------

// TestIntelItemFromExtraction covers the extraction → ItemInput field
// mapping: preferred field names, fallbacks, non-string values skipped,
// malformed JSON → empty item.
func TestIntelItemFromExtraction(t *testing.T) {
	t.Parallel()

	enc := func(v any) []byte {
		b, _ := json.Marshal(v)
		return b
	}

	tests := []struct {
		name               string
		raw                []byte
		wantTitle, wantSum string
		wantURL            string
	}{
		{
			name: "primary fields",
			raw: enc(map[string]any{
				intelExtractionKeyTitle:      map[string]any{intelExtractionKeyValue: intelTestVisaBulletinTitle},
				intelExtractionKeySummary:    map[string]any{intelExtractionKeyValue: "New rules"},
				intelExtractionKeyArticleURL: map[string]any{intelExtractionKeyValue: "https://x.example/1"},
			}),
			wantTitle: intelTestVisaBulletinTitle, wantSum: "New rules", wantURL: "https://x.example/1",
		},
		{
			name: "fallback names",
			raw: enc(map[string]any{
				"name":        map[string]any{intelExtractionKeyValue: "Grant fair"},
				"description": map[string]any{intelExtractionKeyValue: "desc"},
				"url":         map[string]any{intelExtractionKeyValue: "https://x.example/2"},
			}),
			wantTitle: "Grant fair", wantSum: "desc", wantURL: "https://x.example/2",
		},
		{
			name: "empty and non-string values skipped",
			raw: enc(map[string]any{
				intelExtractionKeyTitle:   map[string]any{intelExtractionKeyValue: "  "},
				intelExtractionKeySummary: map[string]any{intelExtractionKeyValue: 42},
				"name":                    map[string]any{intelExtractionKeyValue: "Fallback name"},
			}),
			wantTitle: "Fallback name",
		},
		{name: "malformed JSON", raw: []byte(`{nope`), wantTitle: ""},
		{name: "empty object", raw: []byte(`{}`), wantTitle: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := intelItemFromExtraction(tt.raw)
			if got.Title != tt.wantTitle || got.Summary != tt.wantSum || got.URL != tt.wantURL {
				t.Errorf("intelItemFromExtraction = %+v, want title=%q summary=%q url=%q", got, tt.wantTitle, tt.wantSum, tt.wantURL)
			}
		})
	}
}

// TestIntelRelevanceMapTopics covers category-map topic resolution:
// custom mode ignores the map (nil without a settings read), filtered
// resolves the source's categories, legacy scalar category falls back,
// and the live system_settings JSON wins over the embedded default.
func TestIntelRelevanceMapTopics(t *testing.T) {
	ctx := t.Context()

	oldSettings := appSettings

	t.Cleanup(func() { appSettings = oldSettings })

	appSettings = relevanceTestSettings{}

	t.Run("custom mode returns nil", func(t *testing.T) {
		ch := sources.Channel{RelevanceMode: string(sources.RelevanceCustom)}
		src := gen.IntelSource{Category: "visa"}

		if got := intelRelevanceMapTopics(ctx, ch, src); got != nil {
			t.Errorf("custom mode topics = %v, want nil", got)
		}
	})

	t.Run("filtered resolves embedded category map", func(t *testing.T) {
		ch := sources.Channel{RelevanceMode: string(sources.RelevanceFiltered)}
		src := gen.IntelSource{Category: "visa"}

		got := intelRelevanceMapTopics(ctx, ch, src)
		if len(got) == 0 {
			t.Fatal("filtered mode returned no topics")
		}
		// Embedded map seeds visa → includes "visa".
		found := false

		for _, tp := range got {
			if tp == "visa" {
				found = true
			}
		}

		if !found {
			t.Errorf("visa category topics = %v, want to contain \"visa\"", got)
		}
	})

	t.Run("categories array preferred over scalar", func(t *testing.T) {
		ch := sources.Channel{RelevanceMode: string(sources.RelevanceFiltered)}
		src := gen.IntelSource{Category: "visa", Categories: []string{"scholarship"}}
		got := intelRelevanceMapTopics(ctx, ch, src)
		found := false

		for _, tp := range got {
			if tp == "scholarship" {
				found = true
			}
		}

		if !found {
			t.Errorf("categories=[scholarship] topics = %v, want to contain \"scholarship\"", got)
		}
	})

	t.Run("live setting JSON wins", func(t *testing.T) {
		appSettings = relevanceTestSettings{strings: map[string]string{
			"intel.category_method_map": `{"custom_cat":{"entity_types":[],"methods":[],"pipeline":"curate","topics":["bespoke-topic"]}}`,
		}}
		defer func() { appSettings = relevanceTestSettings{} }()

		ch := sources.Channel{RelevanceMode: string(sources.RelevanceFiltered)}
		src := gen.IntelSource{Category: "custom_cat"}

		got := intelRelevanceMapTopics(ctx, ch, src)
		if len(got) != 1 || got[0] != "bespoke-topic" {
			t.Errorf("live map topics = %v, want [bespoke-topic]", got)
		}
	})

	t.Run("no categories → nil", func(t *testing.T) {
		ch := sources.Channel{RelevanceMode: string(sources.RelevanceFiltered)}
		if got := intelRelevanceMapTopics(ctx, ch, gen.IntelSource{}); got != nil {
			t.Errorf("topics = %v, want nil", got)
		}
	})
}

// TestIntelEvaluateRelevance exercises the production gate function with
// stubbed package vars: settings tune the thresholds, the registered
// classifier port decides the borderline band, and a nil Valkey client
// disables the cache/counter (classifier skipped — cap unenforceable).
func TestIntelEvaluateRelevance(t *testing.T) {
	ctx := t.Context()

	oldSettings, oldCls, oldRdb := appSettings, intelRelevanceClassifier, rdb

	t.Cleanup(func() { appSettings, intelRelevanceClassifier, rdb = oldSettings, oldCls, oldRdb })

	appSettings = relevanceTestSettings{}
	rdb = nil

	ch := sources.Channel{RelevanceMode: string(sources.RelevanceFiltered), RelevanceTopics: []string{"visa"}}

	t.Run("on_topic passes", func(t *testing.T) {
		v, err := intelEvaluateRelevance(ctx, relevance.ItemInput{Title: "New visa rules"}, ch, nil)
		if err != nil || v != relevance.VerdictOnTopic {
			t.Fatalf("verdict = %v, %v; want on_topic", v, err)
		}
	})

	t.Run("off_topic drops", func(t *testing.T) {
		v, err := intelEvaluateRelevance(ctx, relevance.ItemInput{Title: "Local football scores"}, ch, nil)
		if err != nil || v != relevance.VerdictOffTopic {
			t.Fatalf("verdict = %v, %v; want off_topic", v, err)
		}
	})

	t.Run("classifier_enabled=false skips the borderline band", func(t *testing.T) {
		appSettings = relevanceTestSettings{bools: map[string]bool{"intel.relevance.classifier_enabled": false}}
		defer func() { appSettings = relevanceTestSettings{} }()

		cls := &fakeRelevanceClassifier{onTopic: true}
		intelRelevanceClassifier = cls

		defer func() { intelRelevanceClassifier = nil }()

		// Borderline-scoring item: one summary hit in a longer body.
		item := relevance.ItemInput{
			Title:   "Weekly ministry roundup",
			Summary: "New guidance covers permits and the visa bulletin plus routine notices for residents.",
		}

		v, err := intelEvaluateRelevance(ctx, item, ch, nil)
		if err != nil || v != relevance.VerdictBorderline {
			t.Fatalf("verdict = %v, %v; want borderline", v, err)
		}

		if cls.calls != 0 {
			t.Fatalf("classifier calls = %d, want 0 (disabled)", cls.calls)
		}
	})

	t.Run("thresholds honoured from settings", func(t *testing.T) {
		appSettings = relevanceTestSettings{floats: map[string]float64{
			"intel.relevance.on_topic_threshold": 0.9,
		}}
		defer func() { appSettings = relevanceTestSettings{} }()

		// 0.25-density hit no longer clears a 0.9 on-threshold → not on_topic.
		v, err := intelEvaluateRelevance(ctx, relevance.ItemInput{Title: "Visa requirements for Nigerians"}, ch, nil)
		if err != nil || v == relevance.VerdictOnTopic {
			t.Fatalf("verdict = %v, %v; want non-on_topic under raised threshold", v, err)
		}
	})
}

// TestIntelRelevanceCallFor covers the extract-path channel resolution:
// nil gate → nil context; wired gate with no channel row → synthetic
// filtered channel scoped to the source id.
func TestIntelRelevanceCallFor(t *testing.T) {
	ctx := t.Context()

	oldGate, oldSrcStore := intelRelevanceGate, intelSourcesStore

	t.Cleanup(func() { intelRelevanceGate, intelSourcesStore = oldGate, oldSrcStore })

	t.Run("nil gate → nil", func(t *testing.T) {
		intelRelevanceGate = nil

		if got := intelRelevanceCallFor(ctx, "", gen.IntelRawDocument{}, gen.IntelSource{}); got != nil {
			t.Fatalf("intelRelevanceCallFor = %+v, want nil", got)
		}
	})

	t.Run("no channel → synthetic filtered scoped to source", func(t *testing.T) {
		intelRelevanceGate = intelEvaluateRelevance
		intelSourcesStore = nil // resolveIntelPipelineChannel fails → no channel

		var srcID pgtype.UUID
		if err := srcID.Scan("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"); err != nil {
			t.Fatal(err)
		}

		src := gen.IntelSource{ID: srcID, Category: "visa"}

		got := intelRelevanceCallFor(ctx, "", gen.IntelRawDocument{}, src)
		if got == nil {
			t.Fatal("intelRelevanceCallFor = nil, want synthetic call")
		}

		if got.ch.RelevanceMode != string(sources.RelevanceFiltered) {
			t.Errorf("synthetic channel mode = %q, want filtered", got.ch.RelevanceMode)
		}

		if got.ch.ID != srcID {
			t.Errorf("synthetic channel ID = %v, want source id %v", got.ch.ID, srcID)
		}
		// Category "visa" resolves map topics (embedded default).
		if len(got.mapTopics) == 0 {
			t.Error("mapTopics empty for visa category")
		}
	})
}

// TestRegisterIntelDependencies_InstallsRelevanceGate verifies the
// canonical wiring installs the production gate so the curate/extract
// handlers gate items by default.
func TestRegisterIntelDependencies_InstallsRelevanceGate(t *testing.T) {
	old := intelRelevanceGate

	t.Cleanup(func() { intelRelevanceGate = old })

	intelRelevanceGate = nil
	RegisterIntelDependencies(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	if intelRelevanceGate == nil {
		t.Fatal("RegisterIntelDependencies left intelRelevanceGate nil")
	}
}

// ---------------------------------------------------------------------------
// Live-DB tests (gated on JC_TEST_DATABASE_URL via wireIntelChannelDeps)
// ---------------------------------------------------------------------------

// TestHandleIntelCurateChannel_RelevanceGate exercises the production gate
// end to end on the curate path: a topical curated record persists as
// 'extracted' + enqueues dedup; an off-topic one persists as 'off_topic'
// with its external_key (re-crawl dedup) and enqueues nothing.
func TestHandleIntelCurateChannel_RelevanceGate(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	// Install the production gate — wireIntelChannelDeps sets package vars
	// directly so the seam is still nil here.
	setRelevanceGate(t, intelEvaluateRelevance)

	// Pin the trust gate off so relevance routing is under test in
	// isolation — the default source fixture is trust_level=1, which would
	// otherwise auto-publish under the spec-default ceiling (2). The fake
	// returns reader fallbacks for the relevance knobs, matching the
	// nil-settings defaults intelEvaluateRelevance uses.
	oldSettings := appSettings
	appSettings = fakeSettingsReader{ints: map[string]int{"intel.curate.auto_publish_trust_max": 0}}

	t.Cleanup(func() { appSettings = oldSettings })

	// Category "news" seeds map topics (migration, visa, diaspora, …).
	src := mkIntelTestSource(t, srcStore, "rel-gate-src", nil)
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "rss"
		a.Pipeline = "curate"
		a.EntityTypes = []string{intelEntityNews}
		a.RelevanceMode = "filtered"
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<rss/>relgate"),
		ContentHash: "relgatehash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	setIntelCurator(t, &fakeIntelCurator{recs: []IntelCuratedRecord{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      "New student visa rules for diaspora applicants",
				intelExtractionKeyArticleURL: "https://news.example.com/visa-1",
			}),
			ConfidenceOverall: 1.0,
			ExternalKey:       "https://news.example.com/visa-1",
			EntityType:        intelEntityNews,
		},
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      "Local football league results announced",
				intelExtractionKeyArticleURL: "https://news.example.com/sport-9",
			}),
			ConfidenceOverall: 1.0,
			ExternalKey:       "https://news.example.com/sport-9",
			EntityType:        intelEntityNews,
		},
	}})

	payload, _ := json.Marshal(intelCurateChannelPayload{
		Version:   intelPayloadVersion,
		SourceID:  src.ID.String(),
		ChannelID: ch.ID.String(),
		RawDocID:  rawDoc.ID.String(),
	})

	if err := HandleIntelCurateChannel(t.Context(), asynq.NewTask(TypeIntelCurateChannel, payload)); err != nil {
		t.Fatalf("HandleIntelCurateChannel: %v", err)
	}

	drainIntelPipelineOutbox(t)

	rows, err := database.Writer.Query(t.Context(),
		`SELECT external_key, status FROM intel_records WHERE raw_document_id = $1 ORDER BY external_key`, rawDoc.ID)
	if err != nil {
		t.Fatalf("query records: %v", err)
	}
	defer rows.Close()

	statuses := map[string]string{}

	for rows.Next() {
		var key, status string
		if err := rows.Scan(&key, &status); err != nil {
			t.Fatalf("scan: %v", err)
		}

		statuses[key] = status
	}

	if statuses["https://news.example.com/visa-1"] != intelStatusExtracted {
		t.Errorf("topical record status = %q, want extracted", statuses["https://news.example.com/visa-1"])
	}

	if statuses["https://news.example.com/sport-9"] != intelStatusOffTopic {
		t.Errorf("off-topic record status = %q, want off_topic", statuses["https://news.example.com/sport-9"])
	}

	// Only the on-topic record enqueues dedup.
	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 1 {
		t.Errorf("dedup tasks = %d, want 1 (off_topic must not enqueue)", n)
	}

	// Re-crawl dedup: a second run re-gates the off-topic item, but its
	// external_key row already exists → still exactly 2 rows, still 1 dedup.
	if err := HandleIntelCurateChannel(t.Context(), asynq.NewTask(TypeIntelCurateChannel, payload)); err != nil {
		t.Fatalf("HandleIntelCurateChannel re-run: %v", err)
	}

	var n int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_records WHERE raw_document_id = $1`, rawDoc.ID).Scan(&n); err != nil {
		t.Fatalf("count records: %v", err)
	}

	if n != 2 {
		t.Errorf("records after re-crawl = %d, want 2 (external_key dedup)", n)
	}
}

// TestHandleIntelExtract_RelevanceGate exercises the post-extraction gate:
// extracted records are evaluated on their title/summary/article_url and
// off-topic ones land as 'off_topic' without a dedup enqueue. A stub gate
// keeps the test independent of topic scoring (covered by the package
// tests + the curate live test above).
func TestHandleIntelExtract_RelevanceGate(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	setRelevanceGate(t, func(_ context.Context, item relevance.ItemInput, _ sources.Channel, _ []string) (relevance.Verdict, error) {
		if item.URL == "https://news.example.com/off" {
			return relevance.VerdictOffTopic, nil
		}

		return relevance.VerdictOnTopic, nil
	})

	src := mkIntelTestSource(t, srcStore, "rel-ext-src", nil)
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{intelEntityNews}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		// ≥20 visible chars — HasExtractableText skips thinner HTML as
		// JS-shell/blank pages before the extractor runs.
		Body:        []byte("<html><body><article><h1>News page</h1><p>Visa bulletin and sports coverage.</p></article></body></html>"),
		ContentHash: "relexthash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      intelTestVisaBulletinTitle,
				intelExtractionKeyArticleURL: "https://news.example.com/on",
			}),
			ConfidenceOverall: 0.9,
			ExternalKey:       "on-1",
		},
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      "Sports roundup",
				intelExtractionKeyArticleURL: "https://news.example.com/off",
			}),
			ConfidenceOverall: 0.9,
			ExternalKey:       "off-1",
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelExtract(t.Context(), asynq.NewTask(TypeIntelExtract, payload)); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	rows, err := database.Writer.Query(t.Context(),
		`SELECT external_key, status FROM intel_records WHERE raw_document_id = $1 ORDER BY external_key`, rawDoc.ID)
	if err != nil {
		t.Fatalf("query records: %v", err)
	}
	defer rows.Close()

	statuses := map[string]string{}

	for rows.Next() {
		var key, status string
		if err := rows.Scan(&key, &status); err != nil {
			t.Fatalf("scan: %v", err)
		}

		statuses[key] = status
	}

	if statuses["on-1"] != intelStatusExtracted {
		t.Errorf("on-topic record status = %q, want extracted", statuses["on-1"])
	}

	if statuses["off-1"] != intelStatusOffTopic {
		t.Errorf("off-topic record status = %q, want off_topic", statuses["off-1"])
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 1 {
		t.Errorf("dedup tasks = %d, want 1", n)
	}
}

// TestIntelRelevanceCall_VerdictFailOpen covers the worker-side fail-open:
// a gate error passes the item instead of dropping it.
func TestIntelRelevanceCall_VerdictFailOpen(t *testing.T) {
	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictBorderline, errors.New("gateway down")
	})

	rc := &intelRelevanceCall{ch: sources.Channel{}}
	if got := rc.verdict(t.Context(), relevance.ItemInput{Title: "x"}, "test"); got != relevance.VerdictOnTopic {
		t.Fatalf("verdict on error = %v, want on_topic (fail-open)", got)
	}
}

const extractionAssistReviewReason = "support_contradicted:title"

// assertJSONSemanticallyEqual compares JSONB values after database
// canonicalization. jsonb does not preserve object key order or insignificant
// whitespace, so byte equality is not the persistence contract.
func assertJSONSemanticallyEqual(t *testing.T, label string, got, want []byte) {
	t.Helper()

	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("%s: got invalid JSON %s: %v", label, got, err)
	}

	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("%s: fixture invalid JSON %s: %v", label, want, err)
	}

	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("%s = %s, want semantically %s", label, got, want)
	}
}

// TestHandleIntelExtract_ExtractionAssistReview covers the worker-side
// routing contract for System One extraction assist: the row is persisted
// with diagnostics, parked in review_required, audited, and not enqueued to
// dedup. Gated on JC_TEST_DATABASE_URL through wireIntelChannelDeps.
func TestHandleIntelExtract_ExtractionAssistReview(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOnTopic, nil
	})

	src := mkIntelTestSource(t, srcStore, "assist-review-src", func(a *gen.CreateIntelSourceParams) {
		a.Category = "scholarship"
	})
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{"scholarship"}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<html><body><article><h1>Scholarship page</h1><p>Example scholarship evidence.</p></article></body></html>"),
		ContentHash: "assistreviewhash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	diagnosticConfidence := []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":true}`)
	diagnosticEvidence := []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`)
	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle: "Example Scholarship",
			}),
			ConfidenceOverall: 0.25,
			ExternalKey:       "assist-review-1",
			Confidence:        diagnosticConfidence,
			Evidence:          diagnosticEvidence,
			RequiresReview:    true,
			ReviewReason:      extractionAssistReviewReason,
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: ch.ID.String(),
	})

	task := asynq.NewTask(TypeIntelExtract, payload)
	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	var (
		status               string
		confidence, evidence []byte
	)
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status, confidence, evidence FROM intel_records WHERE raw_document_id = $1 AND external_key = $2`,
		rawDoc.ID, "assist-review-1").Scan(&status, &confidence, &evidence); err != nil {
		t.Fatalf("load record: %v", err)
	}

	if status != intelStatusReviewRequired {
		t.Errorf("status = %q, want review_required", status)
	}

	assertJSONSemanticallyEqual(t, "confidence diagnostic", confidence, diagnosticConfidence)
	assertJSONSemanticallyEqual(t, "evidence diagnostic", evidence, diagnosticEvidence)

	// A retry re-runs extraction but collides with the atomically routed row.
	// The existing row wins and the machine audit entry is not duplicated.
	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract retry: %v", err)
	}

	var routeLogCount int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log rl JOIN intel_records ir ON ir.id = rl.intel_record_id WHERE ir.raw_document_id = $1 AND ir.external_key = $2 AND rl.action = 'route_to_review'`,
		rawDoc.ID, "assist-review-1").Scan(&routeLogCount); err != nil {
		t.Fatalf("count review logs: %v", err)
	}

	if routeLogCount != 1 {
		t.Fatalf("route_to_review logs = %d, want exactly 1 after retry", routeLogCount)
	}

	var (
		action, note string
		actorIsNull  bool
	)
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT action, note, actor_user_id IS NULL FROM intel_review_log rl JOIN intel_records ir ON ir.id = rl.intel_record_id WHERE ir.raw_document_id = $1 AND ir.external_key = $2`,
		rawDoc.ID, "assist-review-1").Scan(&action, &note, &actorIsNull); err != nil {
		t.Fatalf("load review log: %v", err)
	}

	if action != "route_to_review" || !strings.Contains(note, "systemone extraction assessment: "+extractionAssistReviewReason) || !actorIsNull {
		t.Errorf("review log action/note/actor_null = %q/%q/%v", action, note, actorIsNull)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Errorf("dedup tasks = %d, want 0", n)
	}
}

// TestHandleIntelExtract_ExtractionAssistOffTopicPrecedence verifies that the
// existing relevance gate keeps topicality precedence: even when extraction
// assist requests review, an off-topic record stops as off_topic without a
// machine review-routing audit entry or dedup enqueue.
func TestHandleIntelExtract_ExtractionAssistOffTopicPrecedence(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOffTopic, nil
	})

	src := mkIntelTestSource(t, srcStore, "assist-offtopic-src", func(a *gen.CreateIntelSourceParams) {
		a.Category = "scholarship"
	})
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{"scholarship"}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<html><body><article><h1>Scholarship page</h1><p>Example scholarship evidence.</p></article></body></html>"),
		ContentHash: "assistofftopichash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle: "Example Scholarship",
			}),
			ConfidenceOverall: 0.25,
			ExternalKey:       "assist-offtopic-1",
			Confidence:        []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":true}`),
			Evidence:          []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
			RequiresReview:    true,
			ReviewReason:      extractionAssistReviewReason,
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelExtract(t.Context(), asynq.NewTask(TypeIntelExtract, payload)); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	var status string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status FROM intel_records WHERE raw_document_id = $1 AND external_key = $2`,
		rawDoc.ID, "assist-offtopic-1").Scan(&status); err != nil {
		t.Fatalf("load record: %v", err)
	}

	if status != intelStatusOffTopic {
		t.Errorf("status = %q, want off_topic", status)
	}

	var reviewLogCount int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log rl JOIN intel_records ir ON ir.id = rl.intel_record_id WHERE ir.raw_document_id = $1 AND ir.external_key = $2 AND rl.action = 'route_to_review'`,
		rawDoc.ID, "assist-offtopic-1").Scan(&reviewLogCount); err != nil {
		t.Fatalf("count review logs: %v", err)
	}

	if reviewLogCount != 0 {
		t.Errorf("route_to_review logs = %d, want 0 for off-topic record", reviewLogCount)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Errorf("dedup tasks = %d, want 0", n)
	}
}

// TestHandleIntelExtract_RetryReenqueuesDedupForExtractedRow covers the crash
// window between row insertion and the original dedup enqueue. A retry may
// skip the duplicate row, but only after repairing the missing pipeline edge.
func TestHandleIntelExtract_RetryReenqueuesDedupForExtractedRow(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOnTopic, nil
	})

	src := mkIntelTestSource(t, srcStore, "extract-recover-src", nil)
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{intelEntityNews}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<html><body><article><h1>News page</h1><p>Visa bulletin and migration coverage.</p></article></body></html>"),
		ContentHash: "extractrecoverhash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	// Simulate the row left behind by a crash after insert but before the
	// original dedup enqueue. It is still in the pre-dedup 'extracted' state.
	stranded, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      src.ID,
		RawDocumentID: rawDoc.ID,
		EntityType:    intelEntityNews,
		ExternalKey:   "recover-dedup-1",
		Extracted:     []byte(`{"title":{"value":"Visa bulletin","confidence":0.9,"evidence":"Visa bulletin"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create stranded record: %v", err)
	}

	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      intelTestVisaBulletinTitle,
				intelExtractionKeyArticleURL: "https://news.example.com/recover",
			}),
			ConfidenceOverall: 0.9,
			ExternalKey:       "recover-dedup-1",
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: ch.ID.String(),
	})
	task := asynq.NewTask(TypeIntelExtract, payload)

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	tasks := pendingTasks(t, inspector, TypeIntelDedup)
	if len(tasks) != 1 {
		t.Fatalf("dedup tasks = %d, want 1 recovery enqueue", len(tasks))
	}

	var dedupPayload intelRecordPayload
	if err := json.Unmarshal(tasks[0].Payload, &dedupPayload); err != nil {
		t.Fatalf("decode dedup payload: %v", err)
	}

	if dedupPayload.RecordID != stranded.ID.String() {
		t.Errorf("recovery dedup record id = %q, want stranded row %q", dedupPayload.RecordID, stranded.ID.String())
	}

	// A second extraction retry must be idempotent. The unique dedup edge is
	// already pending, so enqueue dedup reports duplicate-as-success rather
	// than turning the extraction task into a retry loop.
	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("HandleIntelExtract retry: %v", err)
	}

	drainIntelPipelineOutboxAllowingDuplicates(t)

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 1 {
		t.Errorf("dedup tasks after retry = %d, want 1", n)
	}

	var count int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_records WHERE source_id = $1 AND external_key = $2`,
		src.ID, "recover-dedup-1").Scan(&count); err != nil {
		t.Fatalf("count records: %v", err)
	}

	if count != 1 {
		t.Errorf("record count = %d, want 1", count)
	}
}

func mkIntelExtractRawFixture(t *testing.T, srcStore *sources.Store, intelDocStore *stores.Store, prefix string) (gen.IntelSource, gen.IntelRawDocument) {
	t.Helper()

	src := mkIntelTestSource(t, srcStore, prefix+"-src", func(a *gen.CreateIntelSourceParams) {
		a.Category = "scholarship"
	})
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{"scholarship"}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<html><body><article><h1>Scholarship page</h1><p>Example scholarship evidence.</p></article></body></html>"),
		ContentHash: prefix + "hash",
	})
	if err != nil {
		t.Fatalf("create raw doc %s: %v", prefix, err)
	}

	return src, rawDoc
}

// TestHandleIntelExtract_ExtractionAssistCrossSourceWarning verifies that a
// review-parked assisted row still receives the dedup lane's cross-source
// conflict signal before it stops for human review.
//
//nolint:gocyclo // live-database integration test keeps the routing assertions explicit.
func TestHandleIntelExtract_ExtractionAssistCrossSourceWarning(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	oldDedupService := intelDedupService
	intelDedupService = dedup.NewService(intelDocStore)

	t.Cleanup(func() { intelDedupService = oldDedupService })

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOnTopic, nil
	})

	otherSrc, otherRawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "assist-cross-other")

	if _, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      otherSrc.ID,
		RawDocumentID: otherRawDoc.ID,
		EntityType:    "scholarship",
		ExternalKey:   "shared-scholarship-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	}); err != nil {
		t.Fatalf("create cross-source record: %v", err)
	}

	_, rawDoc := mkIntelExtractRawFixture(t, srcStore, intelDocStore, "assist-cross")

	diagnosticConfidence := []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":true,"review_reasons":["support_contradicted:title"]}`)
	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle: "Example Scholarship",
			}),
			ConfidenceOverall: 0.25,
			ExternalKey:       "shared-scholarship-key",
			Confidence:        diagnosticConfidence,
			Evidence:          []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
			RequiresReview:    true,
			ReviewReason:      extractionAssistReviewReason,
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: rawDoc.ChannelID.String(),
	})

	if err := HandleIntelExtract(t.Context(), asynq.NewTask(TypeIntelExtract, payload)); err != nil {
		t.Fatalf("HandleIntelExtract: %v", err)
	}

	drainIntelPipelineOutbox(t)

	var (
		status     string
		confidence []byte
	)
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT status, confidence FROM intel_records WHERE raw_document_id = $1 AND external_key = $2`,
		rawDoc.ID, "shared-scholarship-key").Scan(&status, &confidence); err != nil {
		t.Fatalf("load assisted record: %v", err)
	}

	if status != intelStatusReviewRequired {
		t.Errorf("status = %q, want review_required", status)
	}

	var diagnostic map[string]any
	if err := json.Unmarshal(confidence, &diagnostic); err != nil {
		t.Fatalf("confidence diagnostic invalid JSON: %v", err)
	}

	if diagnostic["cross_source_conflict"] != true {
		t.Errorf("cross_source_conflict diagnostic = %#v, want true", diagnostic["cross_source_conflict"])
	}

	reasons, ok := diagnostic["review_reasons"].([]any)
	if !ok {
		t.Fatalf("review_reasons = %#v, want array", diagnostic["review_reasons"])
	}

	foundReason := false

	for _, reason := range reasons {
		if reason == "cross_source_conflict" {
			foundReason = true
		}
	}

	if !foundReason {
		t.Errorf("review_reasons = %#v, missing cross_source_conflict", reasons)
	}

	var note string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT note FROM intel_review_log rl JOIN intel_records ir ON ir.id = rl.intel_record_id WHERE ir.raw_document_id = $1 AND ir.external_key = $2 AND rl.action = 'route_to_review'`,
		rawDoc.ID, "shared-scholarship-key").Scan(&note); err != nil {
		t.Fatalf("load review log: %v", err)
	}

	if !strings.Contains(note, "cross_source_conflict") {
		t.Errorf("review note = %q, want cross_source_conflict", note)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Errorf("dedup tasks = %d, want 0 for review-parked assisted row", n)
	}
}

// TestHandleIntelExtract_EnqueueFailureRetriesAndRecovers exercises the full
// crash-window repair path: the first attempt commits the row but cannot
// reach Asynq, returns a retryable error, and the retry re-enqueues dedup
// instead of silently skipping the duplicate database row.
func TestHandleIntelExtract_EnqueueFailureRetriesAndRecovers(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	setRelevanceGate(t, func(context.Context, relevance.ItemInput, sources.Channel, []string) (relevance.Verdict, error) {
		return relevance.VerdictOnTopic, nil
	})

	src := mkIntelTestSource(t, srcStore, "extract-enqueue-failure-src", nil)
	ch := mkIntelTestChannel(t, srcStore, src, func(a *gen.CreateIntelSourceChannelParams) {
		a.CrawlMethod = "static"
		a.Pipeline = "extract"
		a.EntityTypes = []string{intelEntityNews}
	})

	rawDoc, err := intelDocStore.CreateIntelRawDocument(t.Context(), gen.CreateIntelRawDocumentParams{
		SourceID:    src.ID,
		ChannelID:   ch.ID,
		Url:         ch.EntryUrl,
		HttpStatus:  200,
		HttpHeaders: []byte(`{}`),
		Body:        []byte("<html><body><article><h1>News page</h1><p>Visa bulletin and migration coverage.</p></article></body></html>"),
		ContentHash: "extractenqueuefailurehash",
	})
	if err != nil {
		t.Fatalf("create raw doc: %v", err)
	}

	ext := &fakeIntelExtractor{results: []IntelExtractResult{
		{
			RawExtraction: marshalCuratedExtraction(t, map[string]any{
				intelExtractionKeyTitle:      intelTestVisaBulletinTitle,
				intelExtractionKeyArticleURL: "https://news.example.com/enqueue-recovery",
			}),
			ConfidenceOverall: 0.9,
			ExternalKey:       "enqueue-failure-1",
			Confidence:        []byte(`{"schema":"intel.systemone_extraction_assist/v1","requires_review":false,"review_reasons":[]}`),
			Evidence:          []byte(`{"schema":"intel.systemone_extraction_assist/v1","fields":{}}`),
		},
	}}

	oldExt := intelExtractor
	intelExtractor = ext

	t.Cleanup(func() { intelExtractor = oldExt })

	payload, _ := json.Marshal(intelExtractPayload{
		Version:   intelPayloadVersion,
		RawDocID:  rawDoc.ID.String(),
		ChannelID: ch.ID.String(),
	})
	task := asynq.NewTask(TypeIntelExtract, payload)

	oldClient := intelAsynqClient
	unreachableClient := asynq.NewClient(asynq.RedisClientOpt{Addr: intelTestUnreachableRedisAddr})
	intelAsynqClient = unreachableClient

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("first HandleIntelExtract with unreachable relay hint: %v", err)
	}

	var recordID string
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT id::text FROM intel_records WHERE source_id = $1 AND external_key = $2`,
		src.ID, "enqueue-failure-1").Scan(&recordID); err != nil {
		t.Fatalf("row should have committed with its durable edge: %v", err)
	}

	var outboxRows int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_pipeline_outbox WHERE task_type = $1 AND payload->>'record_id' = $2`,
		TypeIntelDedup, recordID).Scan(&outboxRows); err != nil {
		t.Fatalf("count dedup outbox rows: %v", err)
	}

	if outboxRows != 1 {
		t.Fatalf("dedup outbox rows after queue outage = %d, want 1", outboxRows)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelDedup)); n != 0 {
		t.Fatalf("dedup tasks before relay drain = %d, want 0", n)
	}

	intelAsynqClient = oldClient
	_ = unreachableClient.Close()

	drainIntelPipelineOutbox(t)

	tasks := pendingTasks(t, inspector, TypeIntelDedup)
	if len(tasks) != 1 {
		t.Fatalf("dedup tasks after relay drain = %d, want 1", len(tasks))
	}

	if err := HandleIntelExtract(t.Context(), task); err != nil {
		t.Fatalf("retry HandleIntelExtract: %v", err)
	}

	// The retry re-crawl refreshes the durable edge. Draining it cannot create
	// a second dedup task because the identical edge is still unique/pending;
	// the row remains durable rather than treating the lease as proof of success.
	drainIntelPipelineOutboxAllowingDuplicates(t)

	tasks = pendingTasks(t, inspector, TypeIntelDedup)
	if len(tasks) != 1 {
		t.Fatalf("dedup tasks after extraction retry = %d, want 1", len(tasks))
	}

	var dedupPayload intelRecordPayload
	if err := json.Unmarshal(tasks[0].Payload, &dedupPayload); err != nil {
		t.Fatalf("decode dedup payload: %v", err)
	}

	if dedupPayload.RecordID != recordID {
		t.Errorf("recovery dedup record id = %q, want %q", dedupPayload.RecordID, recordID)
	}
}

func TestExtractionAssistDiagnosticsRequireReview(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		confidence string
		want       bool
	}{
		{"unassisted empty object", `{}`, false},
		{"malformed", `{`, false},
		{"assisted pass", `{"schema":"intel.systemone_extraction_assist/v1","requires_review":false}`, false},
		{"assisted review", `{"schema":"intel.systemone_extraction_assist/v1","requires_review":true}`, true},
		{"assisted missing boolean is conservative", `{"schema":"intel.systemone_extraction_assist/v1"}`, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := extractionAssistDiagnosticsRequireReview([]byte(tc.confidence)); got != tc.want {
				t.Errorf("extractionAssistDiagnosticsRequireReview = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestHandleIntelDedup_CrossSourceConflictExcludesCandidateSelfMatch proves
// the extraction-time insert does not mask conflict detection: the dedup
// same-source lookup must ignore the candidate row itself, otherwise every
// candidate is misclassified as an update and the cross-source branch is
// unreachable.
func TestHandleIntelDedup_CrossSourceConflictExcludesCandidateSelfMatch(t *testing.T) {
	database, srcStore, intelDocStore, inspector := wireIntelChannelDeps(t)

	oldDedupService := intelDedupService
	intelDedupService = dedup.NewService(intelDocStore)

	t.Cleanup(func() { intelDedupService = oldDedupService })

	makeFixture := func(prefix string) (gen.IntelSource, gen.IntelRawDocument) {
		t.Helper()

		return mkIntelExtractRawFixture(t, srcStore, intelDocStore, prefix)
	}

	otherSrc, otherRawDoc := makeFixture("dedup-cross-other")
	if _, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      otherSrc.ID,
		RawDocumentID: otherRawDoc.ID,
		EntityType:    "scholarship",
		ExternalKey:   "dedup-cross-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	}); err != nil {
		t.Fatalf("create other-source record: %v", err)
	}

	candidateSrc, candidateRawDoc := makeFixture("dedup-cross-candidate")

	candidate, err := intelDocStore.CreateIntelRecord(t.Context(), gen.CreateIntelRecordParams{
		SourceID:      candidateSrc.ID,
		RawDocumentID: candidateRawDoc.ID,
		EntityType:    "scholarship",
		ExternalKey:   "dedup-cross-key",
		Extracted:     []byte(`{"title":{"value":"Example Scholarship","confidence":0.9,"evidence":"Example Scholarship"}}`),
		Confidence:    []byte(`{}`),
		Evidence:      []byte(`{}`),
		GeoSpaceIds:   []pgtype.UUID{},
	})
	if err != nil {
		t.Fatalf("create candidate record: %v", err)
	}

	payload, _ := json.Marshal(intelRecordPayload{
		Version:   intelPayloadVersion,
		RecordID:  candidate.ID.String(),
		ChannelID: candidateRawDoc.ChannelID.String(),
	})

	if err := HandleIntelDedup(t.Context(), asynq.NewTask(TypeIntelDedup, payload)); err != nil {
		t.Fatalf("HandleIntelDedup: %v", err)
	}

	var status string
	if err := database.Writer.QueryRow(t.Context(), `SELECT status FROM intel_records WHERE id = $1`, candidate.ID).Scan(&status); err != nil {
		t.Fatalf("load candidate status: %v", err)
	}

	if status != intelStatusReviewRequired {
		t.Errorf("candidate status = %q, want review_required cross-source conflict", status)
	}

	var conflictLogs int
	if err := database.Writer.QueryRow(t.Context(),
		`SELECT count(*) FROM intel_review_log WHERE intel_record_id = $1 AND action = 'conflict_detected'`, candidate.ID).Scan(&conflictLogs); err != nil {
		t.Fatalf("count conflict logs: %v", err)
	}

	if conflictLogs != 1 {
		t.Errorf("conflict logs = %d, want 1", conflictLogs)
	}

	if n := len(pendingTasks(t, inspector, TypeIntelPublishGate)); n != 0 {
		t.Errorf("publish gate tasks = %d, want 0 for conflicted record", n)
	}
}
