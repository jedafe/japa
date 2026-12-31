// Package ai — tools_media.go implements the media library tool handlers
// for the AI Agent Executor (Section 103 "Media Library Agent Tools",
// 2026-12-10 amendment).
//
// Tools implemented here:
//
//   - media.ingest_url — fetch a remote media URL into the caller's library
//     through the SSRF-guarded ingest path, with source attribution
//   - media.update     — update alt text/caption on caller-owned media
//   - media.delete     — soft-delete caller-owned media
//   - media.list       — list/search the caller's own uploads
//   - media.get        — read a single media row from the caller's library
//
// Every tool is ownership-scoped to the caller — the same envelope the
// member REST routes enforce (/me/media, PATCH /media/{id}, DELETE
// /media/{id}). Cross-account media management stays on the admin web
// surface deliberately.
//
// Privacy: media rows have no ai_exempt column; the executor's RBAC gate
// enforces each tool's required_permission (media.upload, media.edit_own,
// media.delete_own, media.library.view_own).
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Media
// Library Agent Tools)
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// ErrMediaNotFound is the wiring-layer translation of media.ErrMediaNotFound
// (the ai package cannot import internal/media — cycle risk). Owner-scoped
// mutations surface it for missing, deleted, or foreign-owned rows so the
// tools never report success for a write that matched nothing.
var ErrMediaNotFound = errors.New("media not found")

// ErrIngestTypeRestricted is the wiring-layer translation of
// media.ErrIngestTypeRestricted. media.ingest_url surfaces it as
// media_type_restricted — the admin-configured upload policy
// (media.allowed_video_types / content.allowed_upload_types) rejected the
// fetched type, so choosing a different asset is the remedy, not retrying.
var ErrIngestTypeRestricted = errors.New("media type restricted by upload policy")

// ---------------------------------------------------------------------------
// media.ingest_url
// ---------------------------------------------------------------------------

type mediaIngestURLArgs struct {
	URL      string  `json:"url"`
	Filename *string `json:"filename,omitempty"`
	AltText  *string `json:"alt_text,omitempty"`
	Caption  *string `json:"caption,omitempty"`
	// Source attribution — provenance is a first-class input. Persisted
	// into the media row's source-credit columns.
	SourcePlatform        *string `json:"source_platform,omitempty"`
	SourcePhotographer    *string `json:"source_photographer,omitempty"`
	SourcePhotographerURL *string `json:"source_photographer_url,omitempty"`
	SourceLicense         *string `json:"source_license,omitempty"`
	SourceLicenseURL      *string `json:"source_license_url,omitempty"`
	SourcePhotoID         *string `json:"source_photo_id,omitempty"`
}

// MediaIngestURLHandler implements media.ingest_url — fetch a remote media
// URL into the caller's library. The service layer enforces the SSRF
// guard, size cap, content-sniffed MIME validation, and virus-scan
// enqueue; the handler adds attribution mapping and post-insert alt
// text/caption application.
func MediaIngestURLHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		var a mediaIngestURLArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if strings.TrimSpace(a.URL) == "" {
			return errorToolResult("invalid_arguments", "url is required"), nil
		}

		filename := ""
		if a.Filename != nil {
			filename = *a.Filename
		}
		if filename == "" {
			filename = filenameFromURLPath(a.URL)
		}

		var attribution *MediaAttributionInput
		if a.SourcePlatform != nil || a.SourcePhotographer != nil || a.SourceLicense != nil ||
			a.SourcePhotographerURL != nil || a.SourceLicenseURL != nil || a.SourcePhotoID != nil {
			attribution = &MediaAttributionInput{}
			if a.SourcePlatform != nil {
				attribution.SourcePlatform = *a.SourcePlatform
			}
			if a.SourcePhotographer != nil {
				attribution.SourcePhotographer = *a.SourcePhotographer
			}
			if a.SourcePhotographerURL != nil {
				attribution.SourcePhotographerURL = *a.SourcePhotographerURL
			}
			if a.SourceLicense != nil {
				attribution.SourceLicense = *a.SourceLicense
			}
			if a.SourceLicenseURL != nil {
				attribution.SourceLicenseURL = *a.SourceLicenseURL
			}
			if a.SourcePhotoID != nil {
				attribution.SourcePhotoID = *a.SourcePhotoID
			}
		}

		mediaID, scanEnqueued, err := deps.Media.StoreFromURLWithAttribution(ctx, userID, a.URL, filename, attribution)
		if err != nil {
			if errors.Is(err, ErrIngestTypeRestricted) {
				return errorToolResultWriteFree("media_type_restricted", "the platform's media upload policy does not allow this asset type (video types are limited and admins may restrict formats) — choose a different asset; retrying this URL never helps"), nil
			}

			return errorToolResult("ingest_failed", err.Error()), nil
		}

		// Alt text/caption are not insert params on the media row — they
		// apply through the same owner-scoped metadata update PATCH
		// /media/{id} uses. Failure here does not fail the ingest: the
		// asset exists and media.update can retry the metadata write.
		metadataWarning := ""
		if a.AltText != nil || a.Caption != nil {
			if err := deps.Media.UpdateMetadataOwn(ctx, userID, mediaID, a.AltText, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
				metadataWarning = err.Error()
			}
		}

		out := map[string]any{
			imgToolKeyMediaID: uuidString(mediaID),
			// Reportage, not boilerplate (spec 2026-12-31 §10): true only
			// when the scan task was accepted; false means the nightly
			// sweep is the asset's coverage.
			imgToolKeyScanEnqueued: scanEnqueued,
		}

		if m, err := deps.Media.GetMediaWriter(ctx, mediaID); err == nil {
			out["media"] = mediaRowToMap(deps, &m)
		}
		if metadataWarning != "" {
			out["metadata_warning"] = metadataWarning
		}

		return successToolResult(out), nil
	}
}

// filenameFromURLPath derives a fallback filename from the URL path tail
// so extension-based container hints keep working when the caller omits
// filename.
func filenameFromURLPath(rawURL string) string {
	part := rawURL
	if i := strings.IndexAny(part, "?#"); i >= 0 {
		part = part[:i]
	}
	if i := strings.LastIndex(part, "/"); i >= 0 {
		part = part[i+1:]
	}
	if part == "" || part == "/" {
		return "ingest"
	}

	return part
}

// ---------------------------------------------------------------------------
// media.update
// ---------------------------------------------------------------------------

type mediaUpdateArgs struct {
	MediaID string  `json:"media_id"`
	AltText *string `json:"alt_text,omitempty"`
	Caption *string `json:"caption,omitempty"`
}

// MediaUpdateHandler implements media.update — owner-scoped metadata
// update (alt text/caption), mirroring PATCH /media/{id}.
func MediaUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResultWriteFree("media_unavailable", "media service is not configured"), nil
		}

		var a mediaUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		mediaID, err := scanUUID(a.MediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_media_id", "media_id is not a valid UUID"), nil
		}
		if a.AltText == nil && a.Caption == nil {
			return errorToolResultWriteFree("invalid_arguments", "at least one of alt_text or caption is required"), nil
		}

		if err := deps.Media.UpdateMetadataOwn(ctx, userID, mediaID, a.AltText, a.Caption, nil, nil, nil, pgtype.UUID{}); err != nil {
			if errors.Is(err, ErrMediaNotFound) {
				return errorToolResultWriteFree("media_not_found", "media not found"), nil
			}

			return errorToolResultWriteFree("media_update_failed", err.Error()), nil
		}

		out := map[string]any{"media_id": a.MediaID, "updated": true}
		if m, err := deps.Media.GetMediaWriter(ctx, mediaID); err == nil {
			out["media"] = mediaRowToMap(deps, &m)
		}

		return successToolResult(out), nil
	}
}

// ---------------------------------------------------------------------------
// media.delete
// ---------------------------------------------------------------------------

type mediaDeleteArgs struct {
	MediaID string `json:"media_id"`
}

// MediaDeleteHandler implements media.delete — owner-scoped soft delete
// (Rule 11: never hard-delete in application code).
func MediaDeleteHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResultWriteFree("media_unavailable", "media service is not configured"), nil
		}

		var a mediaDeleteArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		mediaID, err := scanUUID(a.MediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_media_id", "media_id is not a valid UUID"), nil
		}

		if err := deps.Media.DeleteMediaOwn(ctx, userID, mediaID); err != nil {
			if errors.Is(err, ErrMediaNotFound) {
				return errorToolResultWriteFree("media_not_found", "media not found"), nil
			}

			return errorToolResultWriteFree("media_delete_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"media_id": a.MediaID, "deleted": true}), nil
	}
}

// ---------------------------------------------------------------------------
// media.list
// ---------------------------------------------------------------------------

type mediaListArgs struct {
	Query    *string `json:"query,omitempty"`
	MimeType *string `json:"mime_type,omitempty"`
	Limit    int32   `json:"limit,omitempty"`
	Offset   int32   `json:"offset,omitempty"`
}

// MediaListHandler implements media.list — the caller's own uploads,
// newest first, with optional filename/alt-text search and MIME prefix
// filtering.
func MediaListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		var a mediaListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		// Empty deleted/missing filters hit the query's ELSE branch:
		// soft-deleted and missing rows stay invisible, same as the
		// member library route.
		items, total, err := deps.Media.ListMedia(ctx, &userID, a.MimeType, a.Query, nil, nil, "", "", a.Limit, a.Offset)
		if err != nil {
			return errorToolResult("media_list_failed", err.Error()), nil
		}

		results := make([]map[string]any, 0, len(items))
		for i := range items {
			results = append(results, mediaRowToMap(deps, &items[i]))
		}

		return successToolResult(map[string]any{
			"media": results,
			"total": total,
		}), nil
	}
}

// ---------------------------------------------------------------------------
// media.get
// ---------------------------------------------------------------------------

type mediaGetArgs struct {
	MediaID string `json:"media_id"`
}

// MediaGetHandler implements media.get — single-row read inside the
// caller's ownership envelope.
func MediaGetHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Media == nil {
			return errorToolResult("media_unavailable", "media service is not configured"), nil
		}

		var a mediaGetArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		mediaID, err := scanUUID(a.MediaID)
		if err != nil {
			return errorToolResult("invalid_media_id", "media_id is not a valid UUID"), nil
		}

		m, err := deps.Media.GetMedia(ctx, mediaID)
		if err != nil {
			return errorToolResult("media_not_found", fmt.Sprintf("media not found: %v", err)), nil
		}

		// Ownership envelope: the member library surface only ever shows
		// the caller's own uploads, so the agent surface does the same.
		// Cross-account reads stay on the admin web UI.
		if m.UploaderUserID != userID {
			return errorToolResult("media_not_found", "media not found"), nil
		}

		return successToolResult(map[string]any{
			"media": mediaRowToMap(deps, &m),
		}), nil
	}
}

// mediaRowToMap serializes a media row for agent consumption, including
// the serve URL so callers can reference or verify the asset.
func mediaRowToMap(deps *ToolDeps, m *gen.Medium) map[string]any {
	out := map[string]any{
		"media_id":        uuidString(m.ID),
		"mime_type":       m.MimeType,
		"file_size_bytes": m.FileSizeBytes,
		"confirmed":       m.Confirmed,
		"storage_bucket":  m.StorageBucket,
	}
	if m.WidthPx != nil {
		out["width"] = *m.WidthPx
	}
	if m.HeightPx != nil {
		out["height"] = *m.HeightPx
	}
	if m.AltText != nil {
		out["alt_text"] = *m.AltText
	}
	if m.Caption != nil {
		out["caption"] = *m.Caption
	}
	if m.OriginalFilename != "" {
		out["filename"] = m.OriginalFilename
	}
	if m.SourcePlatform != nil {
		out["source_platform"] = *m.SourcePlatform
	}
	if m.SourcePhotographer != nil {
		out["source_photographer"] = *m.SourcePhotographer
	}
	if m.SourceLicense != nil {
		out["source_license"] = *m.SourceLicense
	}
	if m.QuarantineReason != nil {
		out["quarantined"] = true
	}

	// Provenance rides every read response (spec 2026-12-31 §4) — callers
	// make honest placement decisions from it: a real capture must never
	// be confused with a generated illustration. Empty rows (stock,
	// legacy uploads) omit the key rather than emitting noise.
	if len(m.Provenance) > 0 && string(m.Provenance) != "{}" {
		var prov any
		if err := json.Unmarshal(m.Provenance, &prov); err == nil {
			out["provenance"] = prov
		}
	}
	if m.CreatedAt.Valid {
		out["created_at"] = m.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	if deps != nil && deps.Media != nil {
		if url := deps.Media.GetMediaURL(m); url != "" {
			out["url"] = url
		}

		// serve_url is the stable embed form bodies persist — the signed
		// imgproxy url above is display-time only (spec 2026-12-31 §10).
		if serveURL := deps.Media.GetMediaServeURL(m); serveURL != "" {
			out["serve_url"] = serveURL
		}
	}

	return out
}
