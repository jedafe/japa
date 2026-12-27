// studio-image-strip — removes imagery references from a review-gated draft
// whose imported stock photos fail the archival/subject relevance screen
// (spec 2026-12-23 amendment 6). The article then publishes image-free,
// matching the spec-compliant degradation contract, instead of carrying
// mismatched archival photography into review. Recomputes content_hash with
// the canonical function so Rule 12 invariants hold. Operates only on rows
// in a non-published review state — never on live content.
//
// Usage: go run ./cmd/studio-image-strip/ <content-uuid> <media-serve-path-fragment> [--clear-featured]
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/jedafe/japa/internal/content"
	"github.com/jedafe/japa/internal/db"
)

func main() {
	if err := run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 3 {
		return errors.New("usage: studio-image-strip <content-uuid> <media-serve-path-fragment> [--clear-featured]")
	}

	ctx := context.Background()

	database, err := db.New(ctx, "postgres://japa:japa@localhost:5433/japa?sslmode=disable")
	if err != nil {
		return fmt.Errorf("db connect: %w", err)
	}
	defer database.Close()

	contentID := os.Args[1]
	fragment := os.Args[2]

	var (
		body            string
		status          string
		featuredImageID *string
	)

	row := database.Writer.QueryRow(ctx,
		`SELECT body, status, featured_image_id::text FROM contents WHERE id = $1`, contentID)
	if err := row.Scan(&body, &status, &featuredImageID); err != nil {
		return fmt.Errorf("load content: %w", err)
	}

	if status == "published" || status == "live" {
		return fmt.Errorf("refusing to strip published content %s — review-gated rows only", contentID)
	}

	stripped, removed := stripImageEmbed(body, fragment)
	if removed == 0 {
		return fmt.Errorf("no embed referencing %q found in body", fragment)
	}

	// featured_image_id is a separate editorial decision: the inline offender
	// and the featured image are different assets, and the fragment says
	// nothing about whether the featured one is also unfit. Clearing it
	// requires the explicit --clear-featured flag so a surgical inline repair
	// can never silently strip valid featured artwork.
	clearFeatured := len(os.Args) > 3 && os.Args[3] == "--clear-featured"
	featuredCleared := false

	hash := content.ComputeContentHash(stripped)

	if clearFeatured && featuredImageID != nil {
		if _, err := database.Writer.Exec(ctx,
			`UPDATE contents SET body = $1, content_hash = $2, featured_image_id = NULL WHERE id = $3`,
			stripped, hash, contentID); err != nil {
			return fmt.Errorf("update content: %w", err)
		}

		featuredCleared = true
	} else {
		if _, err := database.Writer.Exec(ctx,
			`UPDATE contents SET body = $1, content_hash = $2 WHERE id = $3`,
			stripped, hash, contentID); err != nil {
			return fmt.Errorf("update content: %w", err)
		}
	}

	fmt.Printf("STRIPPED content=%s embeds_removed=%d featured_cleared=%t new_len=%d\n",
		contentID, removed, featuredCleared, len(stripped))

	return nil
}

// stripImageEmbed removes the markdown image line referencing the fragment
// plus an immediately following italic credit line, collapsing the vacated
// blank-line run. Returns the stripped body and how many embeds were removed.
func stripImageEmbed(body, fragment string) (string, int) {
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	removed := 0
	creditLine := regexp.MustCompile(`^\*Photo by .+\*$`)

	for i := 0; i < len(lines); i++ {
		line := lines[i]

		if strings.HasPrefix(line, "![") && strings.Contains(line, fragment) {
			removed++

			if i+1 < len(lines) && creditLine.MatchString(strings.TrimSpace(lines[i+1])) {
				i++
			}

			// The excision vacates one paragraph break: when the embed sat
			// between blank lines, consume the trailing one so the join keeps
			// exactly the original separation. Everything outside the excision
			// stays byte-identical — no document-wide newline rewriting.
			if i+1 < len(lines) && strings.TrimSpace(lines[i+1]) == "" && len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
				i++
			}

			continue
		}

		out = append(out, line)
	}

	return strings.Join(out, "\n"), removed
}
