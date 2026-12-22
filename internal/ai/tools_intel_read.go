// Package ai — tools_intel_read.go implements read-only intelligence tools
// that close the loop for the enqueue-only intel tools: after
// source.crawl_now / record.update_now return "queued", the agent (and MCP
// callers on the same executor) can inspect the resulting sources and
// extracted records instead of firing blind.
//
// Tools implemented here:
//
//   - intel.source.get   source registry row: status/enabled/trust/crawl info
//   - intel.record.get   full intel_records row incl. extracted + evidence JSONB
//   - intel.record.list  lightweight record browser (source/status/entity_type
//     filters; heavy payloads omitted — use record.get)
//
// All are read-only platform data (no user content), so no privacy targets
// are registered. The catalog RBAC gate enforces intel.sources.view /
// intel.review.view per the ai_tools rows (migration 000842).
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Tool Catalog)
// Ref: docs/superpowers/specs/2026-08-19-on-demand-intel-to-content.md
package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/intelligence/extractor/schemas"
	"github.com/jedafe/japa/internal/intelligence/extriple"
)

// intelRecordListCap bounds a single intel.record.list page — the extraction
// catalog is large and agent context windows are not.
const intelRecordListCap = 25

func tsOrNil(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}

	return t.Time.Format(time.RFC3339)
}

// base64Encode returns the standard base64 encoding of b, or "" for empty
// bodies.
func base64Encode(b []byte) string {
	if len(b) == 0 {
		return ""
	}

	return base64.StdEncoding.EncodeToString(b)
}

// rawOrNil wraps a JSONB column as json.RawMessage so the payload embeds
// verbatim instead of base64-encoding under encoding/json.
func rawOrNil(b []byte) any {
	if len(b) == 0 {
		return nil
	}

	return json.RawMessage(b)
}

// ---------------------------------------------------------------------------
// intel.source.get
// ---------------------------------------------------------------------------

type intelSourceGetArgs struct {
	SourceID string `json:"source_id"`
}

// IntelSourceGetHandler returns a ToolHandler that reads a single intel
// source registry row — status, enabled flag, trust, crawl health.
func IntelSourceGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.IntelQuerier == nil {
			return errorToolResult("intel_unavailable", "intel querier is not configured"), nil
		}

		var a intelSourceGetArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.SourceID == "" {
			return errorToolResult("missing_source_id", "source_id is required"), nil
		}

		sourceID, err := scanUUID(a.SourceID)
		if err != nil {
			return errorToolResult("invalid_source_id", "source_id is not a valid UUID"), nil
		}

		src, err := deps.IntelQuerier.GetIntelSource(ctx, sourceID)
		if err != nil {
			return errorToolResult("source_not_found", "intel source not found"), nil
		}

		return successToolResult(map[string]any{
			"id":                   uuidString(src.ID),
			"name":                 src.Name,
			"domain":               src.Domain,
			"source_url":           src.SourceUrl,
			"description":          src.Description,
			"category":             src.Category,
			"categories":           src.Categories,
			"source_type":          src.SourceType,
			"source_kind":          src.SourceKind,
			"trust_level":          src.TrustLevel,
			"crawl_method":         src.CrawlMethod,
			"crawl_frequency":      src.CrawlFrequency,
			"enabled":              src.Enabled,
			"status":               src.Status,
			"last_crawled_at":      tsOrNil(src.LastCrawledAt),
			"last_success_at":      tsOrNil(src.LastSuccessAt),
			"last_error_at":        tsOrNil(src.LastErrorAt),
			"last_error_message":   src.LastErrorMessage,
			"consecutive_failures": src.ConsecutiveFailures,
			"proposed_at":          tsOrNil(src.ProposedAt),
			"approved_at":          tsOrNil(src.ApprovedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// intel.record.get
// ---------------------------------------------------------------------------

type intelRecordGetArgs struct {
	RecordID string `json:"record_id"`
}

// IntelRecordGetHandler returns a ToolHandler that reads a single intel
// record including the full extracted payload, confidence map, and evidence —
// the "what did extraction produce" read.
func IntelRecordGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.IntelQuerier == nil {
			return errorToolResult("intel_unavailable", "intel querier is not configured"), nil
		}

		var a intelRecordGetArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.RecordID == "" {
			return errorToolResult("missing_record_id", "record_id is required"), nil
		}

		recordID, err := scanUUID(a.RecordID)
		if err != nil {
			return errorToolResult("invalid_record_id", "record_id is not a valid UUID"), nil
		}

		rec, err := deps.IntelQuerier.GetIntelRecord(ctx, recordID)
		if err != nil {
			return errorToolResult("record_not_found", "intel record not found"), nil
		}

		return successToolResult(map[string]any{
			"id":                 uuidString(rec.ID),
			"source_id":          uuidString(rec.SourceID),
			"raw_document_id":    uuidString(rec.RawDocumentID),
			"entity_type":        rec.EntityType,
			"external_key":       rec.ExternalKey,
			"status":             rec.Status,
			"confidence_overall": rec.ConfidenceOverall,
			"freshness_score":    rec.FreshnessScore,
			"extracted":          rawOrNil(rec.Extracted),
			"confidence":         rawOrNil(rec.Confidence),
			"evidence":           rawOrNil(rec.Evidence),
			"extracted_at":       tsOrNil(rec.ExtractedAt),
			"last_verified_at":   tsOrNil(rec.LastVerifiedAt),
			"promoted_record_id": uuidString(rec.PromotedRecordID),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// intel.record.list
// ---------------------------------------------------------------------------

type intelRecordListArgs struct {
	SourceID   string `json:"source_id,omitempty"`
	Status     string `json:"status,omitempty"`
	EntityType string `json:"entity_type,omitempty"`
	Limit      int32  `json:"limit,omitempty"`
	Offset     int32  `json:"offset,omitempty"`
}

// IntelRecordListHandler returns a ToolHandler that browses intel records
// with optional source/status/entity_type filters. Payloads are omitted —
// call intel.record.get for the full extraction.
func IntelRecordListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.IntelQuerier == nil {
			return errorToolResult("intel_unavailable", "intel querier is not configured"), nil
		}

		var a intelRecordListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		params := gen.ListIntelRecordsForAgentParams{
			RowLimit:  intelRecordListCap,
			RowOffset: a.Offset,
		}
		if a.Limit > 0 && a.Limit < intelRecordListCap {
			params.RowLimit = a.Limit
		}

		if params.RowOffset < 0 {
			params.RowOffset = 0
		}

		if a.SourceID != "" {
			sourceID, err := scanUUID(a.SourceID)
			if err != nil {
				return errorToolResult("invalid_source_id", "source_id is not a valid UUID"), nil
			}

			params.SourceID = sourceID
		}

		if a.Status != "" {
			params.Status = &a.Status
		}

		if a.EntityType != "" {
			params.EntityType = &a.EntityType
		}

		rows, err := deps.IntelQuerier.ListIntelRecordsForAgent(ctx, params)
		if err != nil {
			return errorToolResult("query_failed", fmt.Sprintf("record list failed: %v", err)), nil
		}

		records := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			records = append(records, map[string]any{
				"id":                 uuidString(r.ID),
				"source_id":          uuidString(r.SourceID),
				"raw_document_id":    uuidString(r.RawDocumentID),
				"entity_type":        r.EntityType,
				"external_key":       r.ExternalKey,
				"status":             r.Status,
				"confidence_overall": r.ConfidenceOverall,
				"freshness_score":    r.FreshnessScore,
				"extracted_at":       tsOrNil(r.ExtractedAt),
				"last_verified_at":   tsOrNil(r.LastVerifiedAt),
				"promoted_record_id": uuidString(r.PromotedRecordID),
			})
		}

		return successToolResult(map[string]any{
			"records": records,
			"count":   len(records),
			"limit":   params.RowLimit,
			"offset":  params.RowOffset,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// intel.raw_document.get
// ---------------------------------------------------------------------------

type intelRawDocumentGetArgs struct {
	ID string `json:"id"`
}

// IntelRawDocumentGetHandler returns a ToolHandler that reads a single raw
// crawled document — the body as base64 (the binary-safe envelope the admin
// REST route already uses), content hash/type, and fetch metadata. This is
// the extraction input for the external-extraction workflow: the agent
// decodes the body, performs extraction in its own session, and submits the
// result through intel.extract_external.
func IntelRawDocumentGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.IntelQuerier == nil {
			return errorToolResult("intel_unavailable", "intel querier is not configured"), nil
		}

		var a intelRawDocumentGetArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.ID == "" {
			return errorToolResult("missing_id", "id is required"), nil
		}

		docID, err := scanUUID(a.ID)
		if err != nil {
			return errorToolResult("invalid_id", "id is not a valid UUID"), nil
		}

		doc, err := deps.IntelQuerier.GetIntelRawDocument(ctx, docID)
		if err != nil {
			return errorToolResult("raw_document_not_found", "intel raw document not found"), nil
		}

		var contentType string
		if doc.ContentType != nil {
			contentType = *doc.ContentType
		}

		return successToolResult(map[string]any{
			"id":           uuidString(doc.ID),
			"source_id":    uuidString(doc.SourceID),
			"channel_id":   uuidString(doc.ChannelID),
			"url":          doc.Url,
			"content_hash": doc.ContentHash,
			"content_type": contentType,
			"http_status":  doc.HttpStatus,
			"retrieved_at": tsOrNil(doc.RetrievedAt),
			"body_b64":     base64Encode(doc.Body),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// intel.extraction_schema.get
// ---------------------------------------------------------------------------

type intelExtractionSchemaGetArgs struct {
	EntityType string `json:"entity_type"`
}

// IntelExtractionSchemaGetHandler returns a ToolHandler that exposes the
// canonical extraction schema for an entity type exactly as the backend
// extraction registry defines it, plus the per-field triple contract the
// intel.extract_external submission must follow. Schemas are defined in
// exactly one place — the registry — so external extractors never hardcode
// a copy that drifts.
func IntelExtractionSchemaGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		var a intelExtractionSchemaGetArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.EntityType == "" {
			return errorToolResult("missing_entity_type", "entity_type is required"), nil
		}

		schema, ok := schemas.ForEntityType(a.EntityType)
		if !ok {
			return errorToolResult("extraction_schema_not_found", fmt.Sprintf("no extraction schema registered for entity type %q", a.EntityType)), nil
		}

		fields := make([]map[string]any, 0, len(schema.Fields))
		for _, f := range schema.Fields {
			fields = append(fields, map[string]any{
				"name":        f.Name,
				"type":        f.Type,
				"required":    f.Required,
				"enum_values": f.EnumValues,
			})
		}

		return successToolResult(map[string]any{
			"entity_type": schema.EntityType,
			"curate_only": schema.CurateOnly,
			"fields":      fields,
			"triple_contract": map[string]any{
				"shape":      "{field: {value, confidence, evidence}}",
				"confidence": "number in [0,1]",
				"evidence":   "non-empty supporting quote or source reference — required for every non-null value (the hallucination guard, enforced)",
			},
			"additional_facts_contract": map[string]any{
				"purpose":      "preserve reader-relevant facts the source states verbatim when the schema has no field for them",
				"keys":         "snake_case, 3-48 chars, no leading underscore (machine provenance keys are reserved)",
				"values":       "non-empty scalar or array of non-empty strings; nested objects are rejected",
				"evidence":     "non-empty verbatim supporting quote required for every fact",
				"max_facts":    extriple.MaxAdditionalFacts,
				"fuzzy_fields": "when a schema field's real value cannot fit its strict type, emit the field name with a _text suffix instead of false precision",
			},
		}), nil
	}
}
