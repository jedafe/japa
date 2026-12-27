// studio-verify — end-to-end composition pipeline verification: creates one
// real studio composition job through the production service path against
// the target database + valkey, so the running worker composes it exactly
// as production would. Use after provider/config changes to verify the
// grounded-composition chain (research → outline → validation → draft)
// end-to-end. Exits non-zero when the job fails or stalls.
//
// Usage: go run ./cmd/studio-verify/ <persona-uuid> <creator-user-uuid>
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/studio"
	"github.com/jedafe/japa/internal/valkey"
	"github.com/jedafe/japa/internal/worker"
)

func main() {
	if err := run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()

	database, err := db.New(ctx, "postgres://japa:japa@localhost:5433/japa?sslmode=disable")
	if err != nil {
		return fmt.Errorf("db connect: %w", err)
	}
	defer database.Close()

	vkClient := valkey.NewWithFallbackConfig(valkey.ClientConfig{Addr: "localhost:6380"})

	settings := config.NewSettings(database, vkClient.Redis())

	asynqClient := worker.NewClient(&worker.Config{RedisAddr: "localhost:6380"})
	defer func() { _ = asynqClient.Close() }()

	enqueuer := worker.NewEnqueuer(asynqClient)

	studioStore := studio.NewStore(database)
	svc := studio.NewService(studioStore, settings)
	svc.SetEnqueuer(enqueuer)

	personaID := pgtype.UUID{}
	if err := personaID.Scan(os.Args[1]); err != nil {
		return fmt.Errorf("bad persona id: %w", err)
	}

	creator := pgtype.UUID{}
	if err := creator.Scan(os.Args[2]); err != nil {
		return fmt.Errorf("bad creator id: %w", err)
	}

	job, err := svc.CreateJob(ctx, creator, studio.CreateJobInput{
		PersonaID:   personaID,
		ContentType: "blog_post",
		TopicPrompt: "What Nigerian students arriving in Toronto need to know about winter clothing — practical first-winter guidance with current 2026 price ranges",
	})
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}

	fmt.Printf("JOB_CREATED id=%s status=%s\n", job.ID.String(), job.Status)

	// Poll for up to 35 minutes — composition through agent providers is
	// tens-of-minutes-scale end to end (multiple minutes-scale sessions per
	// turn; spec 2026-12-23 amendment 3). The studio staleness ceiling
	// (default 30m) means a job still generating past that is dead anyway.
	deadline := time.Now().Add(35 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Second)

		current, err := svc.GetJob(ctx, job.ID)
		if err != nil {
			fmt.Println("poll error:", err)
			continue
		}

		errMsg := ""
		if current.ErrorMessage != nil {
			errMsg = *current.ErrorMessage
		}

		fmt.Printf("POLL status=%s draft=%v err=%s\n", current.Status, current.DraftContentID, errMsg)

		switch current.Status {
		case "draft_ready", "in_review", "approved", "published":
			fmt.Printf("COMPLETED status=%s draft_content_id=%v\n", current.Status, current.DraftContentID)
			return nil
		case "failed":
			return fmt.Errorf("job failed: %s", errMsg)
		}
	}

	return errors.New("timeout: still composing after 35 minutes")
}
