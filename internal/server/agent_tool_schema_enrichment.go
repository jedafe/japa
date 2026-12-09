package server

// Reflected writer-schema enrichment. Kept separate from the reflective
// writer construction so the ai dependency and registry mutation are explicit.
//
// Ref: .jeos/sections/119-mcp-server.md (v1.7)

import (
	"github.com/jedafe/japa/internal/ai"
)

func enrichGenericWriterSchemas(registry *ai.ToolHandlerRegistry, tools *agentToolsRegistry) {
	if registry == nil || tools == nil {
		return
	}

	for toolType, writer := range tools.writers {
		if writer == nil {
			continue
		}
		for _, op := range []struct {
			name  string
			props map[string]any
		}{
			{"create", writer.createProps},
			{"update", writer.updateProps},
			{"assign_geo", writer.updateProps},
		} {
			if len(op.props) == 0 {
				continue
			}

			functionName := toolType + "." + op.name
			cfg, ok := registry.Config(functionName)
			if !ok {
				continue
			}

			params := copyStringAnyMap(cfg.Parameters)
			patch := map[string]any{
				"properties": map[string]any{
					"payload": map[string]any{
						"type":                 "object",
						"properties":           op.props,
						"additionalProperties": true,
					},
				},
			}
			fillMissingSchemaKeys(params, patch)
			registry.SetParameters(functionName, params)
		}
	}
}
