// cmd/approve-queue — one-off dev tool: approves all review_required intel
// records through the same atomic approval boundary as the review API. The
// durable pipeline outbox carries each promote edge; the tool then enqueues
// the relay once as a low-latency hint instead of writing status, audit, and
// queue state in separable steps.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	dbpkg "github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/pipeline"
	"github.com/jedafe/japa/internal/intelligence/stores"
	"github.com/jedafe/japa/internal/worker"
)

func main() {
	ctx := context.Background()

	dbURL := os.Getenv("JC_DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(os.Stderr, "JC_DATABASE_URL is required")
		os.Exit(1)
	}
	redisAddr := os.Getenv("JC_REDIS_ADDR")
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}

	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		panic(err)
	}
	defer conn.Close(ctx)

	database, err := dbpkg.New(ctx, dbURL)
	if err != nil {
		panic(err)
	}
	defer database.Close()

	// Dev reviewer identity — the synthetic Deleted User sentinel.
	reviewer := "ffffffff-0000-0000-0000-000000000001"

	var reviewerUUID pgtype.UUID
	if err := reviewerUUID.Scan(reviewer); err != nil {
		panic(err)
	}

	q := gen.New(conn)
	store := stores.NewStore(database)

	rowList, err := q.ApproveQueueListReviewRecords(ctx)
	if err != nil {
		panic(err)
	}

	fmt.Printf("found %d records awaiting review\n", len(rowList))

	approved := 0

	for _, row := range rowList {
		record, err := store.GetIntelRecord(ctx, row.ID)
		if err != nil {
			fmt.Printf("  %s load failed: %v\n", row.ID.String(), err)
			continue
		}

		moved, err := store.ApproveIntelRecordForPromotion(ctx, row.ID, reviewerUUID, record.Extracted, "approved by reviewer (dev bulk-approve)")
		if err != nil {
			fmt.Printf("  %s approve transaction failed: %v\n", row.ID.String(), err)
			continue
		}

		if !moved {
			fmt.Printf("  %s skipped (state or extraction changed)\n", row.ID.String())
			continue
		}

		approved++

		fmt.Printf("  %s (%s) approved + durable promote edge committed\n", row.ID.String(), row.EntityType)
	}

	client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr})
	defer func() { _ = client.Close() }()

	relayQueued := false

	if approved > 0 {
		if _, err := client.EnqueueContext(ctx, asynq.NewTask(pipeline.TaskPipelineOutbox, []byte(`{}`)), worker.TaskOpts(pipeline.TaskPipelineOutbox)...); err != nil {
			fmt.Printf("pipeline outbox relay enqueue failed; worker sweep will retry: %v\n", err)
		} else {
			relayQueued = true
		}
	}

	fmt.Printf("done: %d approved, relay queued=%t\n", approved, relayQueued)
}
