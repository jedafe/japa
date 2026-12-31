package ai

// tools_media_tags_test.go — unit tests for the §103 media library and
// content tagging agent tools (2026-12-10 amendment) plus the create-time
// tagging parity path.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
)

// ---------------------------------------------------------------------------
// Stubs
// ---------------------------------------------------------------------------

type stubMediaService struct {
	storedURL        string
	storedFilename   string
	storedAttr       *MediaAttributionInput
	storedBytesLen   int
	storedProvenance json.RawMessage
	capturedURL      string
	captureErr       error
	storeBytesErr    error
	scanEnqueued     bool
	scanStateSet     bool
	storeBytesCalls  int
	// storeBytesSucceedFirst lets the first N byte-ingests succeed before
	// storeBytesErr fires — partial multi-image failure injection.
	storeBytesSucceedFirst int
	storeErr               error
	media                  gen.Medium
	getErr                 error
	updatedAlt             *string
	updatedCaption         *string
	updateErr              error
	deleteErr              error
	deletedID              pgtype.UUID
	listItems              []gen.Medium
	listTotal              int32
	listErr                error
	listUploaderArg        *pgtype.UUID
}

func (s *stubMediaService) StoreFromURLWithAttribution(_ context.Context, _ pgtype.UUID, sourceURL, filename string, attribution *MediaAttributionInput) (pgtype.UUID, bool, error) {
	if s.storeErr != nil {
		return pgtype.UUID{}, false, s.storeErr
	}
	s.storedURL = sourceURL
	s.storedFilename = filename
	s.storedAttr = attribution

	return s.media.ID, s.scanState(), nil
}

func (s *stubMediaService) GetMedia(ctx context.Context, mediaID pgtype.UUID) (gen.Medium, error) {
	if s.getErr != nil {
		return gen.Medium{}, s.getErr
	}

	return s.media, nil
}

// GetMediaWriter mirrors the post-mutation confirmation read: the stub
// returns the same row — the writer/reader distinction is invisible at
// this layer.
func (s *stubMediaService) GetMediaWriter(ctx context.Context, mediaID pgtype.UUID) (gen.Medium, error) {
	return s.GetMedia(ctx, mediaID)
}

func (s *stubMediaService) UpdateMetadataOwn(ctx context.Context, uploaderID, mediaID pgtype.UUID, altText, caption *string, width, height *int32, duration *float64, userGroupID pgtype.UUID) error {
	if s.updateErr != nil {
		return s.updateErr
	}
	s.updatedAlt = altText
	s.updatedCaption = caption

	return nil
}

func (s *stubMediaService) DeleteMediaOwn(ctx context.Context, uploaderID, mediaID pgtype.UUID) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.deletedID = mediaID

	return nil
}

func (s *stubMediaService) ListMedia(ctx context.Context, uploaderID *pgtype.UUID, mimeType, query, status, flagged *string, deleted, missing string, limit, offset int32) ([]gen.Medium, int32, error) {
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	s.listUploaderArg = uploaderID

	return s.listItems, s.listTotal, nil
}

func (s *stubMediaService) GetMediaURL(m *gen.Medium) string {
	return "https://media.example.test/" + m.StoragePath
}

func (s *stubMediaService) GetMediaServeURL(m *gen.Medium) string {
	return "/media/serve/" + m.StorageBucket + "/" + m.StoragePath
}

func (s *stubMediaService) CaptureAndStoreScreenshot(_ context.Context, _ pgtype.UUID, req MediaScreenshotInput) (pgtype.UUID, *MediaScreenshotResult, bool, error) {
	if s.captureErr != nil {
		return pgtype.UUID{}, nil, false, s.captureErr
	}

	s.capturedURL = req.URL

	return s.media.ID, &MediaScreenshotResult{
		Width:      1440,
		Height:     900,
		FinalURL:   req.URL,
		CapturedAt: "2026-01-15T10:00:00Z",
	}, s.scanState(), nil
}

func (s *stubMediaService) StoreFromBytes(_ context.Context, _ pgtype.UUID, data []byte, filename string, _ *MediaAttributionInput) (pgtype.UUID, bool, error) {
	if s.storeBytesErr != nil {
		return pgtype.UUID{}, false, s.storeBytesErr
	}

	s.storedBytesLen = len(data)
	s.storedFilename = filename

	return s.media.ID, s.scanState(), nil
}

func (s *stubMediaService) StoreFromBytesWithProvenance(_ context.Context, _ pgtype.UUID, data []byte, filename string, _ *MediaAttributionInput, provenance json.RawMessage) (pgtype.UUID, bool, error) {
	s.storeBytesCalls++

	if s.storeBytesErr != nil && s.storeBytesCalls > s.storeBytesSucceedFirst {
		return pgtype.UUID{}, false, s.storeBytesErr
	}

	s.storedBytesLen = len(data)
	s.storedFilename = filename
	s.storedProvenance = provenance

	return s.media.ID, s.scanState(), nil
}

func (s *stubMediaService) MaxUploadBytes(_ context.Context) int64 {
	return 10 << 20 // 10 MiB test cap
}

// scanState resolves the reported scan-enqueue acceptance — true unless a
// test explicitly unset it, because the armed pipeline is the realistic
// default and false-reportage tests set scanEnqueued=false deliberately
// via scanStateSet.
func (s *stubMediaService) scanState() bool {
	if s.scanStateSet {
		return s.scanEnqueued
	}

	return true
}

type stubTagsService struct {
	slugMap    map[string]pgtype.UUID
	resolveErr error
	listRows   []gen.ListTagsPaginatedRow
	listErr    error
	count      int
}

func (s *stubTagsService) GetOrCreateTagSlugs(ctx context.Context, slugs []string) (map[string]pgtype.UUID, error) {
	if s.resolveErr != nil {
		return nil, s.resolveErr
	}
	out := map[string]pgtype.UUID{}
	for _, slug := range slugs {
		if id, ok := s.slugMap[slug]; ok {
			out[slug] = id
		}
	}

	return out, nil
}

func (s *stubTagsService) ListTagsPaginated(ctx context.Context, params gen.ListTagsPaginatedParams) ([]gen.ListTagsPaginatedRow, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}

	return s.listRows, nil
}

func (s *stubTagsService) CountTagsPaginated(ctx context.Context, q string) (int, error) {
	return s.count, nil
}

type staticPermChecker struct{ allowed map[string]bool }

func (p staticPermChecker) HasPermission(ctx context.Context, userID pgtype.UUID, key string) bool {
	return p.allowed[key]
}

// ---------------------------------------------------------------------------
// content.add_tags
// ---------------------------------------------------------------------------

func TestContentAddTagsHandler_AttachesResolvedSlugs(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: userID},
	}
	tagsSvc := &stubTagsService{slugMap: map[string]pgtype.UUID{"Canada": tagID}}

	deps := &ToolDeps{Content: contentSvc, Tags: tagsSvc}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["Canada"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	m := parseToolResult(t, tr)
	added, _ := m["added"].([]any)
	if len(added) != 1 || added[0] != "canada" {
		t.Fatalf("added = %v, want [canada]", added)
	}
	if len(contentSvc.addedTagIDs) != 1 || contentSvc.addedTagIDs[0] != tagID {
		t.Fatalf("AddContentTag calls = %v, want [%v]", contentSvc.addedTagIDs, tagID)
	}
}

func TestContentAddTagsHandler_IdempotentReattach(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: userID},
		contentTags: map[pgtype.UUID][]gen.ListContentTagsRow{
			contentID: {{ID: tagID, Slug: "canada"}},
		},
	}
	tagsSvc := &stubTagsService{slugMap: map[string]pgtype.UUID{"canada": tagID}}

	deps := &ToolDeps{Content: contentSvc, Tags: tagsSvc}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["canada"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	already, _ := m["already_present"].([]any)
	if len(already) != 1 {
		t.Fatalf("already_present = %v, want 1 entry", already)
	}
	if len(contentSvc.addedTagIDs) != 0 {
		t.Fatalf("expected no AddContentTag calls, got %v", contentSvc.addedTagIDs)
	}
}

func TestContentAddTagsHandler_EnforcesMaxTags(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: userID},
		contentTags: map[pgtype.UUID][]gen.ListContentTagsRow{
			contentID: {
				{ID: mustUUID(t, "00000000-0000-0000-0000-000000000001"), Slug: "a"},
				{ID: mustUUID(t, "00000000-0000-0000-0000-000000000002"), Slug: "b"},
			},
		},
	}
	tagsSvc := &stubTagsService{slugMap: map[string]pgtype.UUID{"c": mustUUID(t, "00000000-0000-0000-0000-000000000003")}}

	deps := &ToolDeps{Content: contentSvc, Tags: tagsSvc, Settings: &stubSettingsReader{intVal: 2}}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["c"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
	if got := parseToolResult(t, tr)["code"]; got != "too_many_tags" {
		t.Fatalf("code = %v, want too_many_tags", got)
	}
}

func TestContentAddTagsHandler_DeniesNonAuthor(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	authorID := mustUUID(t, "00000000-0000-0000-0000-0000000000dd")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: authorID},
	}
	deps := &ToolDeps{
		Content:    contentSvc,
		Tags:       &stubTagsService{slugMap: map[string]pgtype.UUID{"x": mustUUID(t, "00000000-0000-0000-0000-0000000000cc")}},
		Permission: staticPermChecker{allowed: map[string]bool{}},
	}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["x"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
	if got := parseToolResult(t, tr)["code"]; got != "permission_denied" {
		t.Fatalf("code = %v, want permission_denied", got)
	}
}

func TestContentAddTagsHandler_EditAnyHolderCanTagOthers(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	authorID := mustUUID(t, "00000000-0000-0000-0000-0000000000dd")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: authorID},
	}
	deps := &ToolDeps{
		Content:    contentSvc,
		Tags:       &stubTagsService{slugMap: map[string]pgtype.UUID{"x": tagID}},
		Permission: staticPermChecker{allowed: map[string]bool{"content.edit_any": true}},
	}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["x"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}
}

// ---------------------------------------------------------------------------
// content.remove_tags
// ---------------------------------------------------------------------------

func TestContentRemoveTagsHandler_DetachesAttachedSlugs(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: userID},
		contentTags: map[pgtype.UUID][]gen.ListContentTagsRow{
			contentID: {{ID: tagID, Slug: "canada"}},
		},
	}
	deps := &ToolDeps{Content: contentSvc, Tags: &stubTagsService{}}
	handler := ContentRemoveTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["canada","missing"]}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	removed, _ := m["removed"].([]any)
	notPresent, _ := m["not_present"].([]any)
	if len(removed) != 1 || removed[0] != "canada" {
		t.Fatalf("removed = %v, want [canada]", removed)
	}
	if len(notPresent) != 1 || notPresent[0] != "missing" {
		t.Fatalf("not_present = %v, want [missing]", notPresent)
	}
}

// ---------------------------------------------------------------------------
// tags.list
// ---------------------------------------------------------------------------

func TestTagsListHandler_ReturnsCatalog(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{
		Tags: &stubTagsService{
			listRows: []gen.ListTagsPaginatedRow{
				{Slug: "canada", Name: "Canada", FollowerCount: 1200},
			},
			count: 1,
		},
	}
	handler := TagsListHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"query":"can"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	tags, _ := m["tags"].([]any)
	if len(tags) != 1 {
		t.Fatalf("tags len = %d, want 1", len(tags))
	}
	first, _ := tags[0].(map[string]any)
	if first["slug"] != "canada" {
		t.Fatalf("slug = %v, want canada", first["slug"])
	}
}

// ---------------------------------------------------------------------------
// media tools
// ---------------------------------------------------------------------------

func TestMediaIngestURLHandler_StoresWithAttributionAndMetadata(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	mediaID := mustUUID(t, "00000000-0000-0000-0000-0000000000ee")

	svc := &stubMediaService{
		media: gen.Medium{ID: mediaID, UploaderUserID: userID, MimeType: "image/jpeg", StoragePath: "media/x.jpg"},
	}
	deps := &ToolDeps{Media: svc}
	handler := MediaIngestURLHandler(deps)

	args := `{"url":"https://images.example.test/photo.jpg","alt_text":"Toronto skyline","source_platform":"unsplash","source_photographer":"Jane","source_license":"cc0"}`
	tr, err := handler(t.Context(), json.RawMessage(args), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success: %s", tr.Status, tr.Content)
	}

	if svc.storedURL != "https://images.example.test/photo.jpg" {
		t.Fatalf("storedURL = %q", svc.storedURL)
	}
	if svc.storedFilename != "photo.jpg" {
		t.Fatalf("storedFilename = %q, want photo.jpg derived from the URL path", svc.storedFilename)
	}
	if svc.storedAttr == nil || svc.storedAttr.SourcePlatform != "unsplash" || svc.storedAttr.SourceLicense != "cc0" {
		t.Fatalf("attribution = %+v, want unsplash/cc0", svc.storedAttr)
	}
	if svc.updatedAlt == nil || *svc.updatedAlt != "Toronto skyline" {
		t.Fatalf("alt text not applied: %v", svc.updatedAlt)
	}

	m := parseToolResult(t, tr)
	if m["media_id"] != mediaID.String() {
		t.Fatalf("media_id = %v, want %v", m["media_id"], mediaID.String())
	}
}

func TestMediaIngestURLHandler_RequiresURL(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Media: &stubMediaService{}}
	handler := MediaIngestURLHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
}

func TestMediaIngestURLHandler_IngestFailurePropagates(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Media: &stubMediaService{storeErr: errors.New("download returned 403")}}
	handler := MediaIngestURLHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"url":"https://x.test/y.jpg"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := parseToolResult(t, tr)["code"]; got != "ingest_failed" {
		t.Fatalf("code = %v, want ingest_failed", got)
	}
}

func TestMediaIngestURLHandler_TypeRestrictedSurfacesDistinctly(t *testing.T) {
	t.Parallel()

	// The wiring layer translates media.ErrIngestTypeRestricted into the
	// ai sentinel; the handler must surface media_type_restricted — not
	// generic ingest_failed — so the agent knows the asset class is
	// policy-blocked and retrying the same URL never helps.
	deps := &ToolDeps{Media: &stubMediaService{storeErr: ErrIngestTypeRestricted}}
	handler := MediaIngestURLHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"url":"https://x.test/movie.mkv"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
	if !strings.Contains(tr.Content, "media_type_restricted") {
		t.Fatalf("content must carry media_type_restricted, got: %s", tr.Content)
	}
	if !strings.Contains(tr.Content, "upload policy") {
		t.Fatalf("content must explain the policy rejection, got: %s", tr.Content)
	}
}

func TestMediaUpdateHandler_RequiresAtLeastOneField(t *testing.T) {
	t.Parallel()

	deps := &ToolDeps{Media: &stubMediaService{}}
	handler := MediaUpdateHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"media_id":"00000000-0000-0000-0000-0000000000ee"}`), pgtype.UUID{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusError {
		t.Fatalf("status = %q, want error", tr.Status)
	}
}

func TestMediaGetHandler_HidesCrossAccountMedia(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	otherUser := mustUUID(t, "00000000-0000-0000-0000-0000000000dd")
	mediaID := mustUUID(t, "00000000-0000-0000-0000-0000000000ee")

	deps := &ToolDeps{Media: &stubMediaService{
		media: gen.Medium{ID: mediaID, UploaderUserID: otherUser},
	}}
	handler := MediaGetHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"media_id":"`+mediaID.String()+`"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := parseToolResult(t, tr)["code"]; got != "media_not_found" {
		t.Fatalf("code = %v, want media_not_found (cross-account reads are indistinguishable from absence)", got)
	}
}

func TestMediaListHandler_ScopesToCaller(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")

	svc := &stubMediaService{
		listItems: []gen.Medium{{ID: mustUUID(t, "00000000-0000-0000-0000-0000000000ee"), UploaderUserID: userID, MimeType: "image/png"}},
		listTotal: 1,
	}
	deps := &ToolDeps{Media: svc}
	handler := MediaListHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"query":"skyline"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("status = %q, want success", tr.Status)
	}
	if svc.listUploaderArg == nil || *svc.listUploaderArg != userID {
		t.Fatalf("list must scope to the caller, got %v", svc.listUploaderArg)
	}
}

// ---------------------------------------------------------------------------
// create-time tagging parity
// ---------------------------------------------------------------------------

func TestAttachTagsAfterCreate_AttachesMergedSlugs(t *testing.T) {
	t.Parallel()

	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{}
	deps := &ToolDeps{
		Content: contentSvc,
		Tags:    &stubTagsService{slugMap: map[string]pgtype.UUID{"Canada": tagID}},
	}

	attached, failed := attachTagsAfterCreate(t.Context(), deps, contentID, []string{"Canada", "canada", " "})
	if len(attached) != 1 || attached[0] != "canada" {
		t.Fatalf("attached = %v, want [canada] (deduped + lowercased)", attached)
	}
	if len(failed) != 0 {
		t.Fatalf("failed = %v, want empty", failed)
	}
	if len(contentSvc.addedTagIDs) != 1 {
		t.Fatalf("expected exactly 1 AddContentTag call, got %d", len(contentSvc.addedTagIDs))
	}
}

func TestAttachTagsAfterCreate_CapsAtMaxTags(t *testing.T) {
	t.Parallel()

	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")

	ids := map[string]pgtype.UUID{
		"a": mustUUID(t, "00000000-0000-0000-0000-0000000000a1"),
		"b": mustUUID(t, "00000000-0000-0000-0000-0000000000a2"),
		"c": mustUUID(t, "00000000-0000-0000-0000-0000000000a3"),
	}

	contentSvc := &stubContentService{}
	deps := &ToolDeps{
		Content:  contentSvc,
		Tags:     &stubTagsService{slugMap: ids},
		Settings: &stubSettingsReader{intVal: 2},
	}

	attached, failed := attachTagsAfterCreate(t.Context(), deps, contentID, []string{"a", "b", "c"})
	if len(attached) != 2 {
		t.Fatalf("attached = %v, want exactly 2 (content.max_tags cap)", attached)
	}
	if len(failed) != 1 || failed["c"] == "" {
		t.Fatalf("failed = %v, want the overflow tag reported — silent truncation corrupts the verification loop", failed)
	}
}

func TestAttachTagsAfterCreate_NegativeMaxTagsNoPanic(t *testing.T) {
	t.Parallel()

	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	contentSvc := &stubContentService{}
	deps := &ToolDeps{
		Content:  contentSvc,
		Tags:     &stubTagsService{slugMap: map[string]pgtype.UUID{}},
		Settings: &stubSettingsReader{intVal: -3},
	}

	// A misconfigured negative cap must neither panic nor attach anything —
	// every tag is reported as overflow.
	attached, failed := attachTagsAfterCreate(t.Context(), deps, contentID, []string{"a"})
	if len(attached) != 0 {
		t.Fatalf("attached = %v, want empty under a zero-clamped cap", attached)
	}
	if len(failed) != 1 {
		t.Fatalf("failed = %v, want the tag reported", failed)
	}
}

func TestContentAddTagsHandler_CreatedByOperatorCanTag(t *testing.T) {
	t.Parallel()

	// §68 delegated posts: the visible author is the persona, the operator
	// who ran the draft is created_by_user_id — REST canModifyContent lets
	// the operator tag, and the agent path must mirror that.
	authorID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	operatorID := mustUUID(t, "00000000-0000-0000-0000-0000000000ab")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	contentSvc := &stubContentService{
		content: gen.GetContentByIDRow{ID: contentID, AuthorID: authorID, CreatedByUserID: operatorID},
	}
	tagsSvc := &stubTagsService{slugMap: map[string]pgtype.UUID{"canada": tagID}}

	deps := &ToolDeps{Content: contentSvc, Tags: tagsSvc}
	handler := ContentAddTagsHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`","tags":["canada"]}`), operatorID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Status != ToolCallStatusSuccess {
		t.Fatalf("created_by operator must be allowed to tag — status = %q: %s", tr.Status, tr.Content)
	}
}

func TestMediaUpdateHandler_NotFoundReportsHonesty(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	mediaID := mustUUID(t, "00000000-0000-0000-0000-0000000000dd")

	mediaSvc := &stubMediaService{updateErr: ErrMediaNotFound}
	deps := &ToolDeps{Media: mediaSvc}
	handler := MediaUpdateHandler(deps)

	alt := "x"
	_ = alt
	tr, err := handler(t.Context(), json.RawMessage(`{"media_id":"`+mediaID.String()+`","alt_text":"x"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "media_not_found" {
		t.Fatalf("code = %v, want media_not_found — zero-rows blindness must never report success", m["code"])
	}
}

func TestMediaDeleteHandler_NotFoundReportsHonesty(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	mediaID := mustUUID(t, "00000000-0000-0000-0000-0000000000dd")

	mediaSvc := &stubMediaService{deleteErr: ErrMediaNotFound}
	deps := &ToolDeps{Media: mediaSvc}
	handler := MediaDeleteHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"media_id":"`+mediaID.String()+`"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m := parseToolResult(t, tr)
	if m["code"] != "media_not_found" {
		t.Fatalf("code = %v, want media_not_found", m["code"])
	}
}

func TestAttachTagsAfterCreate_NilDepsReportsFailures(t *testing.T) {
	t.Parallel()

	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")

	attached, failed := attachTagsAfterCreate(t.Context(), &ToolDeps{}, contentID, []string{"x"})
	if len(attached) != 0 {
		t.Fatalf("attached = %v, want empty", attached)
	}
	if len(failed) != 1 {
		t.Fatalf("failed = %v, want the slug reported", failed)
	}
}

func TestContentReadHandler_IncludesTags(t *testing.T) {
	t.Parallel()

	userID := mustUUID(t, "00000000-0000-0000-0000-0000000000aa")
	contentID := mustUUID(t, "00000000-0000-0000-0000-0000000000bb")
	tagID := mustUUID(t, "00000000-0000-0000-0000-0000000000cc")

	deps := &ToolDeps{
		Content: &stubContentService{
			content: gen.GetContentByIDRow{ID: contentID, AuthorID: userID, Status: "published", Visibility: "public"},
			contentTags: map[pgtype.UUID][]gen.ListContentTagsRow{
				contentID: {{ID: tagID, Slug: "canada"}},
			},
		},
	}
	handler := ContentReadHandler(deps)

	tr, err := handler(t.Context(), json.RawMessage(`{"content_id":"`+contentID.String()+`"}`), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	m := parseToolResult(t, tr)
	content, _ := m["content"].(map[string]any)
	tags, _ := content["tags"].([]any)
	if len(tags) != 1 || tags[0] != "canada" {
		t.Fatalf("tags = %v, want [canada]", tags)
	}
}
