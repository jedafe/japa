package server

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/wiki"
)

// TestWikiDeleteAdapterBindsRealService pins the method-name/signature
// contract newWikiDeleteFunc depends on. The reflective writer once looked
// up "DeleteWikiPage" — a method that does not exist — and reported the
// delete op as backed while every runtime call failed. If DeletePage is
// renamed or its signature changes, this test fails instead of production.
func TestWikiDeleteAdapterBindsRealService(t *testing.T) {
	svc := reflect.ValueOf(&wiki.Service{})
	m := svc.MethodByName("DeletePage")
	if !m.IsValid() {
		t.Fatal("wiki.Service.DeletePage method missing — agent wiki_page.delete adapter is broken")
	}

	mt := m.Type()
	// signature: DeletePage(ctx, pageID pgtype.UUID, force bool) error
	if mt.NumIn() != 3 || mt.NumOut() != 1 {
		t.Fatalf("DeletePage signature drifted: in=%d out=%d", mt.NumIn(), mt.NumOut())
	}
	if mt.In(0) != reflect.TypeOf((*context.Context)(nil)).Elem() {
		t.Fatalf("DeletePage first param must be context.Context, got %v", mt.In(0))
	}
	if mt.In(1) != reflect.TypeOf(pgtype.UUID{}) {
		t.Fatalf("DeletePage second param must be pgtype.UUID, got %v", mt.In(1))
	}
	if mt.In(2).Kind() != reflect.Bool {
		t.Fatalf("DeletePage third param must be bool (force), got %v", mt.In(2))
	}
	if mt.Out(0) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Fatalf("DeletePage must return error, got %v", mt.Out(0))
	}

	// the adapter itself must produce a working closure for the real type
	fn := newWikiDeleteFunc(svc)
	if fn == nil {
		t.Fatal("adapter returned nil closure")
	}
}
