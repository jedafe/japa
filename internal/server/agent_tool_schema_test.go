package server

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/ai"
)

type schemaFixtureInput struct {
	Name        string         `json:"name"`
	Destination string         `json:"destination_space_id"`
	Count       int32          `json:"count"`
	Active      *bool          `json:"is_active"`
	Payload     map[string]any `json:"payload"`
	When        pgtype.Date    `json:"when"`
	ID          string         `json:"id"`
}

type schemaFixtureService struct{}

func (schemaFixtureService) Create(ctx context.Context, input schemaFixtureInput) (map[string]any, error) {
	return nil, nil
}

func TestInputPropertiesForMethod(t *testing.T) {
	props := inputPropertiesForMethod(reflect.ValueOf(schemaFixtureService{}), "Create", false)
	if props == nil {
		t.Fatal("expected reflected properties")
	}
	for _, key := range []string{"name", "destination_space_id", "count", "is_active", "payload", "when"} {
		if _, ok := props[key]; !ok {
			t.Fatalf("missing reflected property %s in %+v", key, props)
		}
	}
	if _, ok := props["id"]; ok {
		t.Fatalf("system-owned id must not be advertised: %+v", props)
	}
	if got := props["count"].(map[string]any)["type"]; got != "integer" {
		t.Fatalf("count type = %v, want integer", got)
	}
	if got := props["when"].(map[string]any)["format"]; got != "date" {
		t.Fatalf("when format = %v, want date", got)
	}
}

func TestEnrichGenericWriterSchemas(t *testing.T) {
	registry := ai.NewToolHandlerRegistry()
	registry.RegisterConfig("visa_route.create", ai.ToolConfig{
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"payload": map[string]any{
					"type":                 "object",
					"description":          "Tool record fields",
					"additionalProperties": true,
				},
			},
			"additionalProperties": true,
		},
	}, "agent.write", pgtype.UUID{})

	writerProps := map[string]any{"name": map[string]any{"type": "string"}}
	tools := &agentToolsRegistry{writers: map[string]*toolWriter{
		"visa_route": {createProps: writerProps},
	}}

	enrichGenericWriterSchemas(registry, tools)

	cfg, ok := registry.Config("visa_route.create")
	if !ok {
		t.Fatal("config missing")
	}
	payload := cfg.Parameters["properties"].(map[string]any)["payload"].(map[string]any)
	props, ok := payload["properties"].(map[string]any)
	if !ok || props["name"].(map[string]any)["type"] != "string" {
		t.Fatalf("payload properties not enriched: %+v", payload)
	}
	if payload["description"] != "Tool record fields" {
		t.Fatalf("seed description overwritten: %+v", payload)
	}
}
