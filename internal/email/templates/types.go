package templates

import "errors"

// Exported var values.
var (
	// ErrTemplateNotFound is a sentinel error: email template not found.
	ErrTemplateNotFound = errors.New("email template not found")
	ErrInvalidType      = errors.New("invalid email template type")
	ErrInvalidTemplate  = errors.New("invalid template syntax")
	// ErrStockTemplateMissing is a sentinel error: the row's slug has no
	// embedded stock content — unreachable in the closed ADR-055 catalog.
	ErrStockTemplateMissing = errors.New("stock email template missing")
)

// Pagination defaults.
const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)
