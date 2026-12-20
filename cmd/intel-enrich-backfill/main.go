// cmd/intel-enrich-backfill — reverse-enrichment of lineage-less intel-shaped
// domain rows (spec .jeos/specs/2026-12-20-intel-enrichment-backfill).
//
// Walks existing scholarships/visa_routes rows born outside the pipeline
// (hand-created, seeded — intel_record_id NULL or not), fetches each row's
// official source, extracts structured data through the real extraction
// machinery, and fills EMPTY columns in place. Fill-empty-only: existing
// content and editorial pins are never overwritten.
//
// Operational shape:
//
//	japa-intel-enrich-backfill -type scholarship -dry-run -limit 5
//	japa-intel-enrich-backfill -type all
//
// The binary wires the same provider environment as the API — settings
// service, dispatcher loaded from ai_providers, the cli runtime — so
// extraction dispatches identically to pipeline extraction, including the
// production-only cli gate.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/enrich"
	"github.com/jedafe/japa/internal/intelligence/extractor"
	"github.com/jedafe/japa/internal/valkey"
)

func main() {
	var (
		typeFl  = flag.String("type", "", "entity type to enrich: scholarship | visa_route | all (required)")
		dryRun  = flag.Bool("dry-run", false, "fetch+extract but write nothing; report what would fill")
		limit   = flag.Int("limit", 0, "max rows per type (0 = all)")
		verbose = flag.Bool("v", false, "debug-level logging")
	)
	flag.Parse()

	if *typeFl == "" {
		slog.Error("-type is required (scholarship | visa_route | all)")
		os.Exit(1)
	}
	if *typeFl != "scholarship" && *typeFl != "visa_route" && *typeFl != "all" {
		slog.Error("unknown -type", "value", *typeFl)
		os.Exit(1)
	}

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})))

	ctx := context.Background()

	database, err := db.New(ctx, resolveDatabaseURL())
	if err != nil {
		slog.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer database.Close()

	vkClient := valkey.NewWithFallbackConfig(valkey.ClientConfig{
		Addr:     resolveValkeyAddr(),
		Password: os.Getenv("JC_VALKEY_PASSWORD"),
	})

	settingsService := config.NewSettings(database, vkClient.Redis())

	// CLI provider runtime — identical wiring to server.go so cli-backed
	// extraction dispatches through the same gate/gauge/lock machinery.
	ai.SetCliCliRuntime(&ai.CliCliRuntime{
		Settings: settingsService,
		Links:    gen.New(database.Writer),
		Gauge:    ai.NewCliGaugeAdapter(vkClient.Redis()),
		TurnLock: ai.NewCliTurnLockAdapter(vkClient.Redis()),
	})

	dispatcher := ai.NewDispatcher()
	providerStore := ai.NewProviderStore(database.Reader, database.Writer)
	if err := ai.LoadAndRegisterProviders(ctx, providerStore, dispatcher, nil); err != nil {
		slog.Error("loading ai providers failed", "error", err)
		os.Exit(1)
	}

	extractionModel := settingsService.GetStringOr(ctx, "intel.extraction_model", "")
	maxRetries := settingsService.GetIntOr(ctx, "intel.extraction_max_retries", 3)
	timeoutSec := settingsService.GetIntOr(ctx, "intel.extraction_timeout_seconds", 60)
	ext := extractor.NewExtractor(
		dispatcher,
		extractor.WithModel(extractionModel),
		extractor.WithMaxRetries(maxRetries),
		extractor.WithTimeout(time.Duration(timeoutSec)*time.Second),
		extractor.WithCache(vkClient.Redis()),
	)

	enricher := enrich.New(ext)
	store := gen.New(database.Writer)

	slog.Info("enrich: starting run",
		"type", *typeFl, "dry_run", *dryRun, "limit", *limit,
		"model", extractionModel)

	run := &runStats{}

	if *typeFl == "scholarship" || *typeFl == "all" {
		rows, err := store.ListScholarshipsForEnrichment(ctx)
		if err != nil {
			slog.Error("listing scholarships failed", "error", err)
			os.Exit(1)
		}
		if *limit > 0 && len(rows) > *limit {
			rows = rows[:*limit]
		}
		slog.Info("enrich: scholarship candidates", "count", len(rows))
		for _, row := range rows {
			out := enricher.EnrichScholarship(ctx, store, row, *dryRun)
			run.record(out)
		}
	}

	if *typeFl == "visa_route" || *typeFl == "all" {
		rows, err := store.ListVisaRoutesForEnrichment(ctx)
		if err != nil {
			slog.Error("listing visa routes failed", "error", err)
			os.Exit(1)
		}
		if *limit > 0 && len(rows) > *limit {
			rows = rows[:*limit]
		}
		slog.Info("enrich: visa_route candidates", "count", len(rows))
		for _, row := range rows {
			out := enricher.EnrichVisaRoute(ctx, store, row, *dryRun)
			run.record(out)
		}
	}

	run.summary()
	if run.failedWrites > 0 {
		os.Exit(1)
	}
}

// runStats tallies outcomes for the final report — the operator's audit
// summary. failedWrites triggers a non-zero exit so scripted runs can alarm.
type runStats struct {
	byStatus     map[string]int
	filledFields int
	failedWrites int
}

func (r *runStats) record(o enrich.RowOutcome) {
	if r.byStatus == nil {
		r.byStatus = map[string]int{}
	}
	r.byStatus[o.Status]++
	r.filledFields += len(o.Filled)
	if o.Status == enrich.StatusUpdateFailed {
		r.failedWrites++
	}
}

func (r *runStats) summary() {
	slog.Info("enrich: run complete",
		"outcomes", fmt.Sprintf("%v", r.byStatus),
		"fields_filled", r.filledFields,
		"failed_writes", r.failedWrites)
}

// resolveDatabaseURL reads the writer DSN from the environment, then .env.
func resolveDatabaseURL() string {
	for _, key := range []string{"DATABASE_URL", "JC_DATABASE_URL"} {
		if url := os.Getenv(key); url != "" {
			return url
		}
	}
	if url := readEnvFile("JC_DATABASE_URL"); url != "" {
		return url
	}
	slog.Error("no DATABASE_URL or JC_DATABASE_URL found")
	os.Exit(1)
	return ""
}

// resolveValkeyAddr mirrors the worker's valkey resolution order.
func resolveValkeyAddr() string {
	for _, key := range []string{"JC_VALKEY_ADDR", "JC_REDIS_ADDR", "REDIS_ADDR", "REDIS_URL"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	if v := readEnvFile("JC_VALKEY_ADDR"); v != "" {
		return v
	}
	return "localhost:6379"
}

// readEnvFile scans ./.env for a key — the host-run dev shape; container
// deployments inject env directly and never hit this path.
func readEnvFile(key string) string {
	data, err := os.ReadFile(".env")
	if err != nil {
		return ""
	}
	for line := range lines(string(data)) {
		if k, v, ok := cutKV(line); ok && k == key {
			return v
		}
	}
	return ""
}

func lines(s string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		start := 0
		for i := 0; i < len(s); i++ {
			if s[i] == '\n' {
				if !yield(s[start:i]) {
					return
				}
				start = i + 1
			}
		}
		if start < len(s) {
			yield(s[start:])
		}
	}
}

func cutKV(line string) (string, string, bool) {
	for i := 0; i < len(line); i++ {
		if line[i] == '=' {
			return line[:i], line[i+1:], true
		}
	}
	return "", "", false
}
