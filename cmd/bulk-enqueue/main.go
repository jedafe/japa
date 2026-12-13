// Command bulk-enqueue fans out seed/enrichment Asynq tasks over DB-selected
// spaces. Modes:
//
//	facts        — wiki:populate_facts for every country/state/city/education space
//	attractions  — wiki:seed_attractions for every country space
//	universities — space:auto_populate for education spaces missing media or wiki content
//	federation   — federation:backfill_optin once; the task keyset-pages
//	               active users and self-continues (§126 backfill)
//
// Env contract matches cmd/requeue-universities (JC_DATABASE_URL,
// JC_VALKEY_ADDR / JC_REDIS_ADDR).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/worker"
)

func main() {
	mode := flag.String("mode", "", "facts | attractions | universities")
	limit := flag.Int("limit", 100, "per-parent attraction limit")
	dryRun := flag.Bool("dry-run", false, "print selected row count only")
	flag.Parse()

	dbURL := os.Getenv("JC_DATABASE_URL")
	if dbURL == "" {
		log.Fatal("JC_DATABASE_URL not set")
	}
	redisAddr := os.Getenv("JC_VALKEY_ADDR")
	if redisAddr == "" {
		redisAddr = os.Getenv("JC_REDIS_ADDR")
	}
	if redisAddr == "" {
		redisAddr = "localhost:6379"
	}
	// Asynq lives on JC_REDIS_DB — the same env the worker reads — or tasks
	// enqueue onto a database no worker ever drains.
	redisDB := 0
	if v, err := strconv.Atoi(os.Getenv("JC_REDIS_DB")); err == nil {
		redisDB = v
	}

	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		log.Fatalf("connecting to DB: %v", err)
	}
	defer pool.Close()

	var queryKind, taskType string
	var payloadFor func(spaceID string) map[string]any

	switch *mode {
	case "facts":
		taskType = worker.TypeWikiPopulateFacts
		queryKind = "facts"
		payloadFor = func(id string) map[string]any {
			return map[string]any{"space_id": id}
		}
	case "attractions":
		taskType = worker.TypeWikiSeedAttractions
		queryKind = "attractions"
		payloadFor = func(id string) map[string]any {
			return map[string]any{"parent_space_id": id, "limit": *limit}
		}
	case "universities":
		taskType = worker.TypeSpaceAutoPopulate
		queryKind = "universities"
		payloadFor = func(id string) map[string]any {
			return map[string]any{"version": "1", "space_id": id}
		}
	case "federation":
		// §126 backfill — a single federation:backfill_optin task that
		// keyset-pages active users and self-continues; the queue does the
		// walking, so there's nothing to SELECT here.
		taskType = worker.TypeFederationBackfillOptin
		client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr, DB: redisDB})
		defer client.Close()
		if *dryRun {
			fmt.Printf("mode=%s task=%s dry-run (would enqueue cursor=\"\")\n", *mode, taskType)
			return
		}
		payload, _ := json.Marshal(map[string]any{"cursor": ""})
		if _, err := client.Enqueue(asynq.NewTask(taskType, payload), worker.TaskOpts(taskType)...); err != nil {
			log.Fatalf("enqueue %s: %v", taskType, err)
		}
		fmt.Printf("mode=%s task=%s processed=1 errors=0\n", *mode, taskType)
		return
	default:
		log.Fatal("-mode must be one of: facts, attractions, universities, federation")
	}

	q := gen.New(pool)
	bg := context.Background()

	var rows []string

	switch queryKind {
	case "facts":
		rows, err = q.BulkEnqueueGeoTypeSpaces(bg)
	case "attractions":
		rows, err = q.BulkEnqueueCountrySpaces(bg)
	default:
		rows, err = q.BulkEnqueueUniversitiesMissingContent(bg)
	}
	if err != nil {
		log.Fatalf("querying spaces: %v", err)
	}

	client := asynq.NewClient(asynq.RedisClientOpt{Addr: redisAddr, DB: redisDB})
	defer client.Close()

	count, errs := 0, 0
	for _, spaceID := range rows {
		if *dryRun {
			count++
			continue
		}
		payload, _ := json.Marshal(payloadFor(spaceID))
		if _, err := client.Enqueue(asynq.NewTask(taskType, payload), worker.TaskOpts(taskType)...); err != nil {
			log.Printf("enqueue error for %s: %v", spaceID, err)
			errs++
			continue
		}
		count++
		if count%5000 == 0 {
			log.Printf("enqueued %d...", count)
		}
	}

	fmt.Printf("mode=%s task=%s processed=%d errors=%d\n", *mode, taskType, count, errs)
}
