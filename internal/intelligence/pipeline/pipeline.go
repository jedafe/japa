// Package pipeline defines the small shared contract for durable
// intelligence-pipeline edge intents. It is dependency-free so stores,
// worker handlers, and agent tools can build identical payload and dedup
// shapes without creating package cycles.
//
// Ref: .jeos/specs/2026-12-17-intel-pipeline-lifecycle-outbox.md
package pipeline

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
)

// Task type constants shared by the pipeline outbox. The worker package
// aliases these into its public task constants; keeping the canonical values
// here lets the stores layer write edge intents without importing worker.
const (
	TaskDedup          = "intel:dedup"
	TaskPublishGate    = "intel:publish_gate"
	TaskPromote        = "intel:promote"
	TaskPostPublish    = "intel:post_publish"
	TaskPipelineOutbox = "intel:pipeline_outbox"
)

// PayloadVersion is the current pipeline payload envelope version.
const PayloadVersion = "v1"

// RecordPayload is the common record-scoped payload propagated through
// dedup → publish_gate → promote. ReviewerUserID is set only for manual
// promotion after human approval. Generation identifies the ingestion
// generation that created the edge; zero means a legacy pre-generation task.
type RecordPayload struct {
	Version        string `json:"version"`
	RecordID       string `json:"record_id"`
	ReviewerUserID string `json:"reviewer_user_id,omitempty"`
	ChannelID      string `json:"channel_id,omitempty"`
	Generation     int64  `json:"generation,omitempty"`
}

// PostPublishPayload is the projection-scoped fan-out payload written after
// a successful promoter write.
type PostPublishPayload struct {
	Version    string `json:"version"`
	RecordID   string `json:"record_id"`
	DomainID   string `json:"domain_id"`
	EntityType string `json:"entity_type"`
	ContentID  string `json:"content_id,omitempty"`
}

// MarshalRecordPayload encodes one record-scoped pipeline payload.
func MarshalRecordPayload(recordID, channelID, reviewerUserID string, generation int64) ([]byte, error) {
	payload, err := json.Marshal(RecordPayload{
		Version:        PayloadVersion,
		RecordID:       recordID,
		ReviewerUserID: reviewerUserID,
		ChannelID:      channelID,
		Generation:     generation,
	})
	if err != nil {
		return nil, fmt.Errorf("pipeline: marshal record payload: %w", err)
	}

	return payload, nil
}

// GenerationMatches reports whether a record-scoped edge belongs to the
// record's current ingestion generation. Generation zero is a legacy
// pre-generation delivery and remains admissible so tasks enqueued before
// this rollout are not dropped; nonzero generations must match exactly.
func GenerationMatches(payloadGeneration, currentGeneration int64) bool {
	return payloadGeneration == 0 || payloadGeneration == currentGeneration
}

// MarshalPostPublishPayload encodes one post-projection fan-out payload.
func MarshalPostPublishPayload(recordID, domainID, entityType, contentID string) ([]byte, error) {
	payload, err := json.Marshal(PostPublishPayload{
		Version:    PayloadVersion,
		RecordID:   recordID,
		DomainID:   domainID,
		EntityType: entityType,
		ContentID:  contentID,
	})
	if err != nil {
		return nil, fmt.Errorf("pipeline: marshal post-publish payload: %w", err)
	}

	return payload, nil
}

// RecordEdgeKey returns the stable pending-edge key for a record-scoped
// pipeline task. One pending edge per task type and record is enough because
// the task always re-reads current row state when it executes.
func RecordEdgeKey(taskType, recordID string) string {
	return "record:" + taskType + ":" + recordID
}

// PostPublishEdgeKey returns the stable pending-edge key for projection
// fan-out. The domain id participates so a repointed projection cannot be
// collapsed into fan-out for the previous projection row.
func PostPublishEdgeKey(recordID, domainID string) string {
	return "post_publish:" + recordID + ":" + domainID
}

// decodeJSON decodes exactly one JSON document using json.Number so numeric
// comparison can remain precise rather than rounding through float64.
func decodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}

	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("pipeline: trailing data after JSON document")
	}

	return value, nil
}

func jsonNumberRat(raw string) (*big.Rat, bool) {
	// big.Rat understands decimal fractions and JSON exponent notation, but
	// an exponent such as 1e1000000000 would make it allocate an enormous
	// integer. Extraction payloads use small scientific values; beyond this
	// generous bound fall back to exact textual comparison instead of turning
	// semantic comparison into a memory-amplification primitive.
	if idx := strings.IndexAny(raw, "eE"); idx >= 0 {
		exponent, err := strconv.Atoi(raw[idx+1:])
		if err != nil || exponent > 4096 || exponent < -4096 {
			return nil, false
		}
	}

	rat, ok := new(big.Rat).SetString(raw)

	return rat, ok
}

func jsonNumbersEqual(a, b json.Number) bool {
	ra, okA := jsonNumberRat(a.String())
	rb, okB := jsonNumberRat(b.String())

	if okA && okB {
		return ra.Cmp(rb) == 0
	}

	return a.String() == b.String()
}

func jsonObjectsEqual(av map[string]any, b any) bool {
	bv, ok := b.(map[string]any)
	if !ok || len(av) != len(bv) {
		return false
	}

	for key, aValue := range av {
		bValue, exists := bv[key]
		if !exists || !jsonValuesEqual(aValue, bValue) {
			return false
		}
	}

	return true
}

func jsonArraysEqual(av []any, b any) bool {
	bv, ok := b.([]any)
	if !ok || len(av) != len(bv) {
		return false
	}

	for i := range av {
		if !jsonValuesEqual(av[i], bv[i]) {
			return false
		}
	}

	return true
}

func jsonValuesEqual(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		return jsonObjectsEqual(av, b)
	case []any:
		return jsonArraysEqual(av, b)
	case json.Number:
		bv, ok := b.(json.Number)

		return ok && jsonNumbersEqual(av, bv)
	default:
		return a == b
	}
}

// JSONEqual compares two JSON documents semantically: object member order,
// insignificant whitespace, and numerically equivalent decimal spellings do
// not matter, while array order and non-numeric values do.
func JSONEqual(a, b []byte) bool {
	av, err := decodeJSON(a)
	if err != nil {
		return false
	}

	bv, err := decodeJSON(b)
	if err != nil {
		return false
	}

	return jsonValuesEqual(av, bv)
}
