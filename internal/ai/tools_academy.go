// Package ai — tools_academy.go implements the Japa Academy tool handlers
// for the AI Agent Executor extended tool catalog (Section 103, Phase 9).
//
// Tools implemented here (Phase 9, tasks 9.02):
//
//   - academy.tracks.list     — list learning tracks
//   - academy.tracks.create    — create a track (admin, HITL)
//   - academy.tracks.update    — update a track
//   - academy.lessons.list     — list lessons
//   - academy.lessons.create   — create a lesson in a module (admin, HITL)
//   - academy.lessons.update   — update a lesson
//   - academy.lessons.reorder  — reorder lessons within a track
//
// Academy operations are on academy.Store, not a Service. Lesson creation
// requires a moduleID — lessons attach to modules, not directly to tracks.
// This is preserved in the handler schema (module_id is required for
// academy.lessons.create).
//
// Privacy: academy data is not user data and has no ai_exempt column, so
// no PrivacyTargetFunc is registered. The executor's RBAC gate enforces
// the required_permission on each tool.
//
// Ref: japaconnect-engineering/sections/103-ai-agent-executor.md (Academy tools)
// Ref: japaconnect-engineering/sections/36-academy-platform.md
// Ref: japaconnect-engineering/roadmaps/ROADMAP-AI-AGENT.md (Phase 9, task 9.02)
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// ---------------------------------------------------------------------------
// academy.tracks.list (task 9.02a)
// ---------------------------------------------------------------------------

// AcademyTracksListHandler returns a ToolHandler that lists all academy
// canAgentSeeAcademyStaffView reports whether the caller holds the
// editorial node that unlocks the administrative curriculum view
// (drafts, unpublished tracks/lessons). A nil checker degrades
// conservatively to the public view.
func canAgentSeeAcademyStaffView(ctx context.Context, deps *ToolDeps, userID pgtype.UUID) bool {
	if deps == nil || deps.Permission == nil {
		return false
	}

	return deps.Permission.HasPermission(ctx, userID, "academy.admin.manage")
}

// academyPublishedModuleTracks resolves module_id → track publication for
// every module of every published track. Non-staff lesson visibility is
// the chain rule from the public REST surface: both the lesson and its
// parent track must be published (§103 cross-surface read enforcement).
func academyPublishedModuleTracks(ctx context.Context, deps *ToolDeps) (map[pgtype.UUID]bool, error) {
	tracks, err := deps.Academy.ListTracks(ctx)
	if err != nil {
		return nil, err
	}

	publishedModules := map[pgtype.UUID]bool{}
	for _, t := range tracks {
		if !t.IsPublished {
			continue
		}
		modules, err := deps.Academy.ListModules(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		for _, m := range modules {
			publishedModules[m.ID] = true
		}
	}

	return publishedModules, nil
}

// tracks for the platform (including drafts — the agent needs to see the
// full catalog for admin operations).
func AcademyTracksListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResult("academy_unavailable", "academy store is not configured"), nil
		}

		tracks, err := deps.Academy.ListTracks(ctx)
		if err != nil {
			return errorToolResult("learn_tracks_list_failed", err.Error()), nil
		}

		staff := canAgentSeeAcademyStaffView(ctx, deps, userID)
		results := make([]map[string]any, 0, len(tracks))
		for _, t := range tracks {
			// Non-staff callers see the public surface exactly: published
			// tracks only.
			if !staff && !t.IsPublished {
				continue
			}
			results = append(results, learnTrackToMap(t))
		}

		return successToolResult(map[string]any{
			"tracks": results,
			"total":  len(results),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// academy.tracks.create (task 9.02b)
// ---------------------------------------------------------------------------

// learnTrackCreateArgs is the LLM-produced argument shape for
// academy.tracks.create.
type learnTrackCreateArgs struct {
	Title                string  `json:"title"`
	Slug                 string  `json:"slug"`
	Description          *string `json:"description,omitempty"`
	Difficulty           string  `json:"difficulty,omitempty"`
	CoverMediaID         string  `json:"cover_media_id,omitempty"`
	IsPublished          bool    `json:"is_published,omitempty"`
	SortOrder            int32   `json:"sort_order,omitempty"`
	Category             *string `json:"category,omitempty"`
	SubscriptionEligible bool    `json:"subscription_eligible,omitempty"`
}

// AcademyTracksCreateHandler returns a ToolHandler that creates an academy
// track. The executor's RBAC gate checks the required_permission
// (academy.admin.manage); the tool config sets requires_hitl = true.
func AcademyTracksCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a learnTrackCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.Title == "" {
			return errorToolResultWriteFree("missing_title", "title is required"), nil
		}

		if a.Slug == "" {
			return errorToolResultWriteFree("missing_slug", "slug is required"), nil
		}

		difficulty := a.Difficulty
		if difficulty == "" {
			difficulty = "beginner"
		}

		coverMediaID, err := optionalUUID(a.CoverMediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_cover_media_id", "cover_media_id is not a valid UUID"), nil
		}

		track, err := deps.Academy.CreateTrack(ctx, AcademyCreateTrackInput{
			Title:                a.Title,
			Slug:                 a.Slug,
			Description:          a.Description,
			Difficulty:           difficulty,
			CoverMediaID:         coverMediaID,
			IsPublished:          a.IsPublished,
			SortOrder:            a.SortOrder,
			Category:             a.Category,
			SubscriptionEligible: a.SubscriptionEligible,
		})
		if err != nil {
			return errorToolResultWriteFree("learn_track_create_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"track_id":     uuidString(track.ID),
			"title":        track.Title,
			"slug":         track.Slug,
			"difficulty":   track.Difficulty,
			"is_published": track.IsPublished,
			"created_at":   timestampString(track.CreatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// academy.tracks.update (task 9.02c)
// ---------------------------------------------------------------------------

// learnTrackUpdateArgs is the LLM-produced argument shape for
// academy.tracks.update.
type learnTrackUpdateArgs struct {
	TrackID              string  `json:"track_id"`
	Title                *string `json:"title,omitempty"`
	Description          *string `json:"description,omitempty"`
	Difficulty           *string `json:"difficulty,omitempty"`
	CoverMediaID         string  `json:"cover_media_id,omitempty"`
	IsPublished          *bool   `json:"is_published,omitempty"`
	SortOrder            *int32  `json:"sort_order,omitempty"`
	Category             *string `json:"category,omitempty"`
	SubscriptionEligible *bool   `json:"subscription_eligible,omitempty"`
}

// AcademyTracksUpdateHandler returns a ToolHandler that updates an academy
// track.
func AcademyTracksUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a learnTrackUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		trackID, err := scanUUID(a.TrackID)
		if err != nil {
			return errorToolResultWriteFree("invalid_track_id", "track_id is not a valid UUID"), nil
		}

		if a.Title != nil && strings.TrimSpace(*a.Title) == "" {
			return errorToolResultWriteFree("invalid_title", "title must not be empty when supplied"), nil
		}

		coverMediaID, err := optionalUUID(a.CoverMediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_cover_media_id", "cover_media_id is not a valid UUID"), nil
		}

		track, err := deps.Academy.UpdateTrack(ctx, trackID, AcademyUpdateTrackInput{
			Title:                a.Title,
			Description:          a.Description,
			Difficulty:           a.Difficulty,
			CoverMediaID:         coverMediaID,
			IsPublished:          a.IsPublished,
			SortOrder:            a.SortOrder,
			Category:             a.Category,
			SubscriptionEligible: a.SubscriptionEligible,
		})
		if err != nil {
			return errorToolResultWriteFree("learn_track_update_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"track_id":     uuidString(track.ID),
			"title":        track.Title,
			"slug":         track.Slug,
			"is_published": track.IsPublished,
			"updated_at":   timestampString(track.UpdatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// academy.lessons.list (task 9.02d)
// ---------------------------------------------------------------------------

// AcademyLessonsListHandler returns a ToolHandler that lists all lessons for
// the platform (admin view, including drafts).
func AcademyLessonsListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResult("academy_unavailable", "academy store is not configured"), nil
		}

		lessons, err := deps.Academy.ListLessons(ctx)
		if err != nil {
			return errorToolResult("learn_lessons_list_failed", err.Error()), nil
		}

		staff := canAgentSeeAcademyStaffView(ctx, deps, userID)
		var publishedModules map[pgtype.UUID]bool
		if !staff {
			var err error
			publishedModules, err = academyPublishedModuleTracks(ctx, deps)
			if err != nil {
				return errorToolResult("learn_lessons_list_failed", err.Error()), nil
			}
		}

		results := make([]map[string]any, 0, len(lessons))
		for _, l := range lessons {
			// Chain rule: the lesson and its parent track must both be
			// published — mirrors the public REST lesson surface.
			if !staff && (!l.IsPublished || !publishedModules[l.ModuleID]) {
				continue
			}
			results = append(results, learnLessonToMap(l))
		}

		return successToolResult(map[string]any{
			"lessons": results,
			"total":   len(results),
		}), nil
	}
}

// validAcademyLessonTypes mirrors the §36 lesson player/authoring vocabulary.
// Keep this in sync with internal/academy/creator's validation; the ai package
// uses mirror types to avoid an import cycle, so the vocabulary is duplicated
// deliberately and pinned by handler tests.
var validAcademyLessonTypes = map[string]bool{
	"article":    true,
	"video":      true,
	"quiz":       true,
	"checklist":  true,
	"youtube":    true,
	"screencast": true,
	"document":   true,
	"audio":      true,
	"link":       true,
}

func validAcademyLessonType(v string) bool {
	return validAcademyLessonTypes[v]
}

// academyLessonUpdateMediaID implements the §103 tri-state lesson media
// contract: nil preserves the attachment (invalid UUID), the empty string
// detaches it (valid zero UUID sentinel in the store query), and a UUID
// replaces it.
func academyLessonUpdateMediaID(v *string) (pgtype.UUID, error) {
	if v == nil {
		return pgtype.UUID{}, nil
	}

	if *v == "" {
		return pgtype.UUID{Valid: true}, nil
	}

	return scanUUID(*v)
}

// ---------------------------------------------------------------------------
// academy.lessons.create (task 9.02e)
// ---------------------------------------------------------------------------

// learnLessonCreateArgs is the LLM-produced argument shape for
// academy.lessons.create. module_id is required — lessons attach to modules,
// not directly to tracks.
type learnLessonCreateArgs struct {
	ModuleID        string  `json:"module_id"`
	Title           string  `json:"title"`
	Slug            string  `json:"slug"`
	LessonType      string  `json:"lesson_type,omitempty"`
	Content         *string `json:"content,omitempty"`
	MediaID         string  `json:"media_id,omitempty"`
	DurationMinutes *int32  `json:"duration_minutes,omitempty"`
	SortOrder       int32   `json:"sort_order,omitempty"`
	IsPublished     bool    `json:"is_published,omitempty"`
	IsPreview       bool    `json:"is_preview,omitempty"`
}

// AcademyLessonsCreateHandler returns a ToolHandler that creates a lesson in
// a module. The executor's RBAC gate checks the required_permission
// (academy.admin.manage); the tool config sets requires_hitl = true.
func AcademyLessonsCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a learnLessonCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if a.Title == "" {
			return errorToolResultWriteFree("missing_title", "title is required"), nil
		}

		if a.Slug == "" {
			return errorToolResultWriteFree("missing_slug", "slug is required"), nil
		}

		moduleID, err := scanUUID(a.ModuleID)
		if err != nil || !moduleID.Valid {
			return errorToolResultWriteFree("missing_or_invalid_module_id", "module_id is required and must be a valid UUID"), nil
		}

		lessonType := a.LessonType
		if lessonType == "" {
			lessonType = "article"
		}
		if !validAcademyLessonType(lessonType) {
			return errorToolResultWriteFree("invalid_lesson_type", "lesson_type must be one of: article, video, quiz, checklist, youtube, screencast, document, audio, link"), nil
		}

		mediaID, err := optionalUUID(a.MediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_media_id", "media_id is not a valid UUID"), nil
		}

		lesson, err := deps.Academy.CreateLesson(ctx, moduleID, AcademyCreateLessonInput{
			Title:           a.Title,
			Slug:            a.Slug,
			LessonType:      lessonType,
			Content:         a.Content,
			MediaID:         mediaID,
			DurationMinutes: a.DurationMinutes,
			SortOrder:       a.SortOrder,
			IsPublished:     a.IsPublished,
			IsPreview:       a.IsPreview,
		})
		if err != nil {
			return errorToolResultWriteFree("learn_lesson_create_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"lesson_id":    uuidString(lesson.ID),
			"module_id":    uuidString(lesson.ModuleID),
			"title":        lesson.Title,
			"slug":         lesson.Slug,
			"lesson_type":  lesson.LessonType,
			"is_published": lesson.IsPublished,
			"created_at":   timestampString(lesson.CreatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// academy.lessons.update (task 9.02f)
// ---------------------------------------------------------------------------

// learnLessonUpdateArgs is the LLM-produced argument shape for
// academy.lessons.update.
type learnLessonUpdateArgs struct {
	LessonID        string  `json:"lesson_id"`
	Title           *string `json:"title,omitempty"`
	LessonType      *string `json:"lesson_type,omitempty"`
	Content         *string `json:"content,omitempty"`
	MediaID         *string `json:"media_id,omitempty"`
	DurationMinutes *int32  `json:"duration_minutes,omitempty"`
	SortOrder       *int32  `json:"sort_order,omitempty"`
	IsPublished     *bool   `json:"is_published,omitempty"`
	IsPreview       *bool   `json:"is_preview,omitempty"`
}

// AcademyLessonsUpdateHandler returns a ToolHandler that updates a lesson.
func AcademyLessonsUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a learnLessonUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		lessonID, err := scanUUID(a.LessonID)
		if err != nil {
			return errorToolResultWriteFree("invalid_lesson_id", "lesson_id is not a valid UUID"), nil
		}

		if a.Title != nil && strings.TrimSpace(*a.Title) == "" {
			return errorToolResultWriteFree("invalid_title", "title must not be empty when supplied"), nil
		}

		if a.LessonType != nil && !validAcademyLessonType(*a.LessonType) {
			return errorToolResultWriteFree("invalid_lesson_type", "lesson_type must be one of: article, video, quiz, checklist, youtube, screencast, document, audio, link"), nil
		}

		mediaID, err := academyLessonUpdateMediaID(a.MediaID)
		if err != nil {
			return errorToolResultWriteFree("invalid_media_id", "media_id is not a valid UUID"), nil
		}

		lesson, err := deps.Academy.UpdateLesson(ctx, lessonID, AcademyUpdateLessonInput{
			Title:           a.Title,
			LessonType:      a.LessonType,
			Content:         a.Content,
			MediaID:         mediaID,
			DurationMinutes: a.DurationMinutes,
			SortOrder:       a.SortOrder,
			IsPublished:     a.IsPublished,
			IsPreview:       a.IsPreview,
		})
		if err != nil {
			return errorToolResultWriteFree("learn_lesson_update_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"lesson_id":    uuidString(lesson.ID),
			"title":        lesson.Title,
			"slug":         lesson.Slug,
			"is_published": lesson.IsPublished,
			"updated_at":   timestampString(lesson.UpdatedAt),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// academy.lessons.reorder (task 9.02g)
// ---------------------------------------------------------------------------

// learnLessonReorderArgs is the LLM-produced argument shape for
// academy.lessons.reorder.
type learnLessonReorderArgs struct {
	Entries []learnLessonReorderEntry `json:"entries"`
}

type learnLessonReorderEntry struct {
	LessonID  string `json:"lesson_id"`
	SortOrder int32  `json:"sort_order"`
}

// AcademyLessonsReorderHandler returns a ToolHandler that reorders lessons
// by updating their sort_order values in bulk.
func AcademyLessonsReorderHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a learnLessonReorderArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if len(a.Entries) == 0 {
			return errorToolResultWriteFree("empty_entries", "at least one reorder entry is required"), nil
		}

		entries := make([]AcademyReorderEntry, 0, len(a.Entries))

		for _, e := range a.Entries {
			id, err := scanUUID(e.LessonID)
			if err != nil {
				return errorToolResultWriteFree("invalid_lesson_id", fmt.Sprintf("lesson_id %q is not a valid UUID", e.LessonID)), nil
			}

			entries = append(entries, AcademyReorderEntry{
				ID:        id,
				SortOrder: e.SortOrder,
			})
		}

		if err := deps.Academy.ReorderLessons(ctx, entries); err != nil {
			return errorToolResultWriteFree("learn_lessons_reorder_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{
			"reordered": len(entries),
		}), nil
	}
}

// ---------------------------------------------------------------------------
// Shared converters
// ---------------------------------------------------------------------------

func learnTrackToMap(t AcademyTrack) map[string]any {
	m := map[string]any{
		"id":           uuidString(t.ID),
		"title":        t.Title,
		"slug":         t.Slug,
		"difficulty":   t.Difficulty,
		"is_published": t.IsPublished,
		"sort_order":   t.SortOrder,
		"created_at":   timestampString(t.CreatedAt),
		"updated_at":   timestampString(t.UpdatedAt),
	}
	if t.Description != nil {
		m["description"] = *t.Description
	}

	return m
}

func learnLessonToMap(l AcademyLesson) map[string]any {
	m := map[string]any{
		"id":           uuidString(l.ID),
		"module_id":    uuidString(l.ModuleID),
		"title":        l.Title,
		"slug":         l.Slug,
		"lesson_type":  l.LessonType,
		"sort_order":   l.SortOrder,
		"is_published": l.IsPublished,
		"is_preview":   l.IsPreview,
		"created_at":   timestampString(l.CreatedAt),
		"updated_at":   timestampString(l.UpdatedAt),
	}
	if l.Content != nil {
		m["content"] = *l.Content
	}

	if l.DurationMinutes != nil {
		m["duration_minutes"] = *l.DurationMinutes
	}

	return m
}

// ---------------------------------------------------------------------------
// Module tools (§103 "Academy Module Tools") — migration 001311.
// ---------------------------------------------------------------------------

type academyModulesListArgs struct {
	TrackID string `json:"track_id"`
}

func academyModuleOut(m *AcademyModule) map[string]any {
	out := map[string]any{
		"id":         uuidString(m.ID),
		"track_id":   uuidString(m.TrackID),
		"title":      m.Title,
		"slug":       m.Slug,
		"sort_order": m.SortOrder,
	}
	if m.Description != nil {
		out["description"] = *m.Description
	}

	return out
}

// AcademyModulesListHandler implements academy.modules.list.
func AcademyModulesListHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResult("academy_unavailable", "academy store is not configured"), nil
		}

		var a academyModulesListArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResult("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		trackID, err := scanUUID(a.TrackID)
		if err != nil {
			return errorToolResult("invalid_track_id", "track_id is not a valid UUID"), nil
		}

		modules, err := deps.Academy.ListModules(ctx, trackID)
		if err != nil {
			return errorToolResult("modules_list_failed", err.Error()), nil
		}

		out := make([]map[string]any, 0, len(modules))
		for i := range modules {
			out = append(out, academyModuleOut(&modules[i]))
		}

		return successToolResult(map[string]any{"modules": out, "total": len(out)}), nil
	}
}

type academyModulesCreateArgs struct {
	TrackID     string  `json:"track_id"`
	Title       string  `json:"title"`
	Slug        string  `json:"slug"`
	Description *string `json:"description"`
	SortOrder   int32   `json:"sort_order"`
}

// AcademyModulesCreateHandler implements academy.modules.create.
func AcademyModulesCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a academyModulesCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if a.Title == "" {
			return errorToolResultWriteFree("invalid_arguments", "title is required"), nil
		}

		trackID, err := scanUUID(a.TrackID)
		if err != nil {
			return errorToolResultWriteFree("invalid_track_id", "track_id is not a valid UUID"), nil
		}

		slug := a.Slug
		if slug == "" {
			slug = academySlugify(a.Title)
		}
		if slug == "" {
			return errorToolResultWriteFree("invalid_arguments", "slug could not be derived from the title; provide slug explicitly"), nil
		}

		m, err := deps.Academy.CreateModule(ctx, trackID, AcademyCreateModuleInput{
			Title:       a.Title,
			Slug:        slug,
			Description: a.Description,
			SortOrder:   a.SortOrder,
		})
		if err != nil {
			return errorToolResultWriteFree("module_create_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"module": academyModuleOut(m)}), nil
	}
}

type academyModulesUpdateArgs struct {
	ModuleID    string  `json:"module_id"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	SortOrder   *int32  `json:"sort_order"`
}

// AcademyModulesUpdateHandler implements academy.modules.update.
func AcademyModulesUpdateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a academyModulesUpdateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		moduleID, err := scanUUID(a.ModuleID)
		if err != nil {
			return errorToolResultWriteFree("invalid_module_id", "module_id is not a valid UUID"), nil
		}

		m, err := deps.Academy.UpdateModule(ctx, moduleID, AcademyUpdateModuleInput{
			Title:       a.Title,
			Description: a.Description,
			SortOrder:   a.SortOrder,
		})
		if err != nil {
			return errorToolResultWriteFree("module_update_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"module": academyModuleOut(m)}), nil
	}
}

type academyModulesReorderArgs struct {
	TrackID   string   `json:"track_id"`
	ModuleIDs []string `json:"module_ids"`
}

// AcademyModulesReorderHandler implements academy.modules.reorder —
// position equals array index, applied through per-module updates.
func AcademyModulesReorderHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a academyModulesReorderArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		trackID, err := scanUUID(a.TrackID)
		if err != nil {
			return errorToolResultWriteFree("invalid_track_id", "track_id is not a valid UUID"), nil
		}
		if len(a.ModuleIDs) == 0 {
			return errorToolResultWriteFree("invalid_arguments", "module_ids must not be empty"), nil
		}

		// Validate every module belongs to the stated track before touching
		// anything — otherwise a mistaken call silently reorders modules
		// across arbitrary tracks, and a mid-loop failure would leave
		// inconsistent ordering behind.
		trackModules, err := deps.Academy.ListModules(ctx, trackID)
		if err != nil {
			return errorToolResultWriteFree("module_reorder_failed", err.Error()), nil
		}
		membership := map[pgtype.UUID]bool{}
		for _, m := range trackModules {
			membership[m.ID] = true
		}

		// Phase 1 — validate every entry before writing anything: a failure
		// deep in the list must not leave a partially applied ordering.
		ids := make([]pgtype.UUID, len(a.ModuleIDs))
		for i, raw := range a.ModuleIDs {
			moduleID, err := scanUUID(raw)
			if err != nil {
				return errorToolResultWriteFree("invalid_module_id", fmt.Sprintf("module_ids[%d] is not a valid UUID", i)), nil
			}
			if !membership[moduleID] {
				return errorToolResultWriteFree("module_not_in_track", fmt.Sprintf("module_ids[%d] does not belong to the track", i)), nil
			}
			ids[i] = moduleID
		}

		// Phase 2 — apply positions in one atomic batch transaction: a
		// mid-loop failure must roll the whole permutation back, not strand
		// the track half-reordered behind an error result.
		entries := make([]AcademyReorderEntry, len(ids))
		for i, moduleID := range ids {
			entries[i] = AcademyReorderEntry{ID: moduleID, SortOrder: int32(i)}
		}

		if err := deps.Academy.ReorderModules(ctx, entries); err != nil {
			return errorToolResultWriteFree("module_reorder_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"reordered": len(a.ModuleIDs)}), nil
	}
}

type academyModulesDeleteArgs struct {
	ModuleID string `json:"module_id"`
}

// AcademyModulesDeleteHandler implements academy.modules.delete.
func AcademyModulesDeleteHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.Academy == nil {
			return errorToolResultWriteFree("academy_unavailable", "academy store is not configured"), nil
		}

		var a academyModulesDeleteArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		moduleID, err := scanUUID(a.ModuleID)
		if err != nil {
			return errorToolResultWriteFree("invalid_module_id", "module_id is not a valid UUID"), nil
		}

		// The academy_lessons module FK is ON DELETE CASCADE — an unguarded
		// delete destroys every lesson in the module. Refuse while lessons
		// remain (§103 "Academy Module Tools"); the caller must move or
		// delete the lessons first.
		lessons, err := deps.Academy.ListLessons(ctx)
		if err != nil {
			return errorToolResultWriteFree("module_delete_failed", err.Error()), nil
		}
		lessonCount := 0
		for _, l := range lessons {
			if l.ModuleID == moduleID {
				lessonCount++
			}
		}
		if lessonCount > 0 {
			return errorToolResultWriteFree("module_not_empty", fmt.Sprintf("module still contains %d lesson(s) — move or delete them first", lessonCount)), nil
		}

		if err := deps.Academy.DeleteModule(ctx, moduleID); err != nil {
			return errorToolResultWriteFree("module_delete_failed", err.Error()), nil
		}

		return successToolResult(map[string]any{"deleted": true, "module_id": a.ModuleID}), nil
	}
}

// academySlugify derives a URL-safe slug from a title — mirrors the wiki
// package's slugify so module slugs match platform conventions when the
// caller omits one (§103 "Academy Module Tools").
func academySlugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))

	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
	}

	return strings.TrimRight(b.String(), "-")
}
