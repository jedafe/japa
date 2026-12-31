package server

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jedafe/japa/internal/ai"
	"github.com/jedafe/japa/internal/media"
)

func TestResurfaceScreenshotSentinelDoesNotDuplicatePrefix(t *testing.T) {
	t.Parallel()

	// The media layer builds sentinel errors as "%w: detail" — the message
	// already begins with the sentinel text. A naive %w: %s re-wrap at the
	// adapter boundary reads "screenshot ingestion failed: screenshot
	// ingestion failed: …" — the resurface helper strips the first prefix
	// while preserving the chain for errors.Is.
	inner := errors.New("insert media row: connection reset")
	mediaErr := fmt.Errorf("%w: %w", media.ErrScreenshotIngestion, inner)

	res := resurfaceScreenshotSentinel(mediaErr, media.ErrScreenshotIngestion, ai.ErrScreenshotIngestion)

	if !errors.Is(res, ai.ErrScreenshotIngestion) {
		t.Fatal("ai sentinel must resolve through the resurface")
	}

	first := strings.Index(res.Error(), "screenshot ingestion failed")
	if first != 0 {
		t.Fatalf("message should lead with the sentinel text: %q", res.Error())
	}

	if strings.Contains(res.Error()[first+1:], "screenshot ingestion failed") {
		t.Fatalf("sentinel text duplicated in the message: %q", res.Error())
	}

	if !strings.Contains(res.Error(), "insert media row: connection reset") {
		t.Fatalf("detail lost in translation: %q", res.Error())
	}
}
