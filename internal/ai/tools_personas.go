// Package ai — tools_personas.go implements the personas.create agent tool
// (Section 104, AI Content Campaigns).
//
// The handler validates the incoming persona definitions and delegates to the
// PersonaProvisioner dependency. The executor's RBAC gate already checks
// persona.manage before dispatch.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// personasCreateArgs is the LLM-produced argument shape for personas.create.
type personasCreateArgs struct {
	Personas []PersonaDefinition `json:"personas"`
}

// PersonasCreateHandler returns a ToolHandler that provisions one or more
// AI personas transactionally.
func PersonasCreateHandler(deps *ToolDeps) ToolHandler {
	return func(ctx context.Context, args json.RawMessage, userID pgtype.UUID) (*ToolResult, error) {
		if deps == nil || deps.PersonaProvisioner == nil {
			return errorToolResultWriteFree("personas_not_configured", "persona provisioning is not configured"), nil
		}

		var a personasCreateArgs
		if err := json.Unmarshal(args, &a); err != nil {
			return errorToolResultWriteFree("invalid_arguments", fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		if len(a.Personas) == 0 {
			return errorToolResultWriteFree("missing_personas", "personas array is required"), nil
		}

		for i, p := range a.Personas {
			if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Slug) == "" {
				return errorToolResultWriteFree("invalid_persona", fmt.Sprintf("persona %d is missing name or slug", i)), nil
			}
			if strings.TrimSpace(p.VoiceID) == "" && strings.TrimSpace(p.VoicePrompt) == "" {
				return errorToolResultWriteFree("invalid_persona", fmt.Sprintf("persona %d must provide voice_id or voice_prompt", i)), nil
			}
		}

		results, err := deps.PersonaProvisioner.ProvisionPersonas(ctx, userID, a.Personas)
		if err != nil {
			return errorToolResultWriteFree("personas_provision_failed", err.Error()), nil
		}

		var provisioned int

		for _, r := range results {
			if r.Error == "" && r.ID != "" {
				provisioned++
			}
		}

		return successToolResult(map[string]any{
			"provisioned_count": provisioned,
			"personas":          results,
		}), nil
	}
}
