// Package worker — wikirefreshprocessor.go: the wiki:refresh_page Asynq task's wiki-service
// dependency seam. Mirrors wikiseedprocessor.go: the wiki package's
// WorkerAdapter implements this interface and registers at startup.
//
// Ref: japaconnect-engineering/specs/2026-12-23-unified-composition-architecture.md (amendment 2)
package worker

import "context"

// WikiRefreshProcessor composes one wiki page revision through the grounded
// pipeline. Implementations must target the page by its exact space/page
// slug pair — never re-derive slugs from titles — so slug-divergent pages
// refresh in place instead of duplicating.
type WikiRefreshProcessor interface {
	RefreshPage(ctx context.Context, spaceSlug, pageSlug, direction, actorUserID string) error
}

// wikiRefreshProcessor is the registered wiki adapter. nil in tests and in
// binaries that never wired the wiki service — the handler skips with a warn
// rather than crashing, matching every other optional processor.
//
//nolint:gochecknoglobals // registration pattern shared across worker handlers
var wikiRefreshProcessor WikiRefreshProcessor

// RegisterWikiRefreshProcessor wires the wiki adapter at server startup.
//
//nolint:gochecknoglobals // registration pattern shared across worker handlers
func RegisterWikiRefreshProcessor(p WikiRefreshProcessor) {
	wikiRefreshProcessor = p
}
