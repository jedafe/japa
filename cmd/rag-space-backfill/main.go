// Command rag-space-backfill runs a bounded, synchronous RAG embedding
// backfill for active spaces. It is the operator-run counterpart of the space
// branch of POST /api/v1/admin/rag/reindex, intended for very large space
// corpora and deploy/ops automation where an interactive admin JWT is not
// available.
//
// The command uses the same active-space enumeration, text composition,
// DB-backed embedding provider catalog, feature flag, language resolution,
// and IndexEntity upsert path as the API reindex flow. It is not an Asynq
// task and creates no additional routes, RBAC nodes, or Valkey keys.
//
// Example:
//
//	/app/japa-rag-space-backfill -workers 4 -progress-every 1000
//
// Ref: japaconnect-engineering/sections/69-rag-knowledge-layer.md
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/features"
	"github.com/jedafe/japa/internal/rag"
	"github.com/jedafe/japa/internal/valkey"
)

const (
	defaultBatchSize     = 100
	defaultWorkers       = 2
	maxWorkers           = 8
	defaultProgressEvery = 1000
)

func main() {
	if err := run(); err != nil {
		slog.Error("rag-space-backfill failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	batchSize := flag.Int("batch-size", defaultBatchSize, "active-space rows enumerated per database batch")
	workers := flag.Int("workers", defaultWorkers, "parallel space indexing workers (maximum 8)")
	maxEntities := flag.Int("max-entities", 0, "maximum spaces to process; 0 means no limit")
	progressEvery := flag.Int("progress-every", defaultProgressEvery, "log progress every N processed spaces; 0 disables periodic progress logs")
	flag.Parse()

	if err := validateBackfillFlags(*batchSize, *workers, *maxEntities, *progressEvery); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolCfg := db.PoolConfig{
		MaxConns:        cfg.DBMaxConns,
		MinConns:        cfg.DBMinConns,
		MaxConnLifetime: time.Duration(cfg.DBMaxConnLifetimeMs) * time.Millisecond,
		MaxConnIdleTime: time.Duration(cfg.DBMaxConnIdleTimeMs) * time.Millisecond,
	}

	var database *db.DB
	if cfg.DatabaseReaderURL != "" {
		database, err = db.NewWithReplica(ctx, cfg.DatabaseURL, cfg.DatabaseReaderURL, poolCfg)
	} else {
		database, err = db.NewWithConfig(ctx, cfg.DatabaseURL, poolCfg)
	}

	if err != nil {
		return fmt.Errorf("creating database pool: %w", err)
	}
	defer database.Close()

	vkClient := valkey.NewWithFallbackConfig(valkey.ClientConfig{
		Addr:          cfg.RedisAddr,
		Password:      cfg.RedisPassword,
		DB:            cfg.RedisDB,
		PoolSize:      cfg.RedisPoolSize,
		DialTimeoutMs: cfg.RedisDialTimeoutMs,
		ReadTimeoutMs: cfg.RedisReadTimeoutMs,
		TLSEnabled:    cfg.RedisTLSEnabled,
	})
	defer vkClient.Close()

	settings := config.NewSettings(database, vkClient.Redis())
	defer settings.Close()

	checker := features.New(database, vkClient.Redis())
	defer checker.Close()

	if !checker.IsEnabled(ctx, "rag.enabled") {
		return errors.New("rag.enabled feature flag is disabled")
	}

	// Register DB-backed providers so indexing resolves the same embedding
	// catalog as the API and workers.
	dispatcher := ai.NewDispatcher()
	providerStore := ai.NewProviderStore(database.Reader, database.Writer)
	if err := ai.LoadAndRegisterProviders(ctx, providerStore, dispatcher, nil); err != nil {
		slog.Warn("rag-space-backfill: loading db-backed providers", "error", err)
	}

	store := rag.NewStore(database)
	svc := rag.NewService(store, settings)
	svc.SetEmbedder(ai.NewRAGEmbedder(dispatcher))
	svc.SetFeatureChecker(checker)
	svc.SetCache(vkClient.Redis())

	if !svc.EmbedderConfigured() {
		return errors.New("no embedding provider is registered for category embedding")
	}

	language := settings.GetStringOr(ctx, "i18n.default_language", "en")

	slog.Info("rag-space-backfill: starting",
		"batch_size", *batchSize,
		"workers", *workers,
		"max_entities", *maxEntities,
		"language", language)

	stats, err := backfillSpaces(ctx, store, svc, language, backfillOptions{
		BatchSize:     int32(*batchSize),
		Workers:       *workers,
		MaxEntities:   int64(*maxEntities),
		ProgressEvery: int64(*progressEvery),
	})

	slog.Info("rag-space-backfill: finished",
		"scanned", stats.Scanned,
		"processed", stats.Processed,
		"indexed", stats.Indexed,
		"skipped", stats.Skipped,
		"failed", stats.Failed)

	if err != nil {
		return err
	}

	if stats.Failed > 0 {
		return fmt.Errorf("completed with %d failed spaces", stats.Failed)
	}

	return nil
}

func validateBackfillFlags(batchSize, workers, maxEntities, progressEvery int) error {
	if batchSize < 1 || batchSize > 500 {
		return fmt.Errorf("batch-size must be between 1 and 500, got %d", batchSize)
	}

	if workers < 1 || workers > maxWorkers {
		return fmt.Errorf("workers must be between 1 and %d, got %d", maxWorkers, workers)
	}

	if maxEntities < 0 {
		return fmt.Errorf("max-entities must be zero or positive, got %d", maxEntities)
	}

	if progressEvery < 0 {
		return fmt.Errorf("progress-every must be zero or positive, got %d", progressEvery)
	}

	return nil
}

type backfillOptions struct {
	BatchSize     int32
	Workers       int
	MaxEntities   int64
	ProgressEvery int64
}

type backfillStats struct {
	Scanned   int64
	Processed int64
	Indexed   int64
	Skipped   int64
	Failed    int64
}

// backfillSpaces enumerates active spaces in database batches and indexes
// independent rows with a bounded worker pool. Enumeration remains serial so
// the operator can bound the run with max-entities; only the expensive
// embedding/upsert work is parallel.
func backfillSpaces(ctx context.Context, store *rag.Store, svc *rag.Service, language string, opts backfillOptions) (backfillStats, error) {
	jobs := make(chan rag.ReindexRef, opts.Workers*2)

	var scanned, processed, indexed, skipped, failed atomic.Int64

	var wg sync.WaitGroup
	for i := 0; i < opts.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			for ref := range jobs {
				select {
				case <-ctx.Done():
					return
				default:
				}

				wasIndexed, err := svc.IndexSpace(ctx, ref, language)
				if err != nil {
					failed.Add(1)
					slog.Warn("rag-space-backfill: index failed", "space_id", ref.ID.String(), "error", err)
				} else if wasIndexed {
					indexed.Add(1)
				} else {
					skipped.Add(1)
				}

				done := processed.Add(1)
				if opts.ProgressEvery > 0 && done%opts.ProgressEvery == 0 {
					slog.Info("rag-space-backfill: progress",
						"processed", done,
						"indexed", indexed.Load(),
						"skipped", skipped.Load(),
						"failed", failed.Load())
				}
			}
		}()
	}

	var enumerateErr error
	var offset int32

enumerate:
	for {
		if opts.MaxEntities > 0 && scanned.Load() >= opts.MaxEntities {
			break
		}

		refs, err := store.ListSpaceIDs(ctx, opts.BatchSize, offset)
		if err != nil {
			enumerateErr = fmt.Errorf("list spaces at offset %d: %w", offset, err)
			break
		}

		if len(refs) == 0 {
			break
		}

		for _, ref := range refs {
			if opts.MaxEntities > 0 && scanned.Load() >= opts.MaxEntities {
				break enumerate
			}

			select {
			case jobs <- ref:
				scanned.Add(1)
			case <-ctx.Done():
				enumerateErr = ctx.Err()
				break enumerate
			}
		}

		offset += opts.BatchSize
	}

	close(jobs)
	wg.Wait()

	stats := backfillStats{
		Scanned:   scanned.Load(),
		Processed: processed.Load(),
		Indexed:   indexed.Load(),
		Skipped:   skipped.Load(),
		Failed:    failed.Load(),
	}

	if enumerateErr != nil {
		return stats, enumerateErr
	}

	if err := ctx.Err(); err != nil {
		return stats, err
	}

	return stats, nil
}
