package server

// agent_tool_schema.go derives JSON-schema property metadata for the generic
// <tool_type>.create/update/assign_geo agent tools from the typed input
// structs of their backing service methods. The ai_tools seed remains the
// catalog baseline; this enrichment only makes the existing free-form
// `payload` object self-describing to MCP and LLM clients. It does not alter
// validation or dispatch behavior.
//
// Ref: .jeos/sections/119-mcp-server.md (v1.7)

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

var (
	schemaTimeType       = reflect.TypeOf(time.Time{})
	schemaRawMessageType = reflect.TypeOf(json.RawMessage{})
	schemaUUIDType       = reflect.TypeOf(pgtype.UUID{})
	schemaTextType       = reflect.TypeOf(pgtype.Text{})
	schemaBoolType       = reflect.TypeOf(pgtype.Bool{})
	schemaInt2Type       = reflect.TypeOf(pgtype.Int2{})
	schemaInt4Type       = reflect.TypeOf(pgtype.Int4{})
	schemaInt8Type       = reflect.TypeOf(pgtype.Int8{})
	schemaFloat4Type     = reflect.TypeOf(pgtype.Float4{})
	schemaFloat8Type     = reflect.TypeOf(pgtype.Float8{})
	schemaNumericType    = reflect.TypeOf(pgtype.Numeric{})
	schemaDateType       = reflect.TypeOf(pgtype.Date{})
	schemaTimestampType  = reflect.TypeOf(pgtype.Timestamp{})
	schemaTimestamptzTyp = reflect.TypeOf(pgtype.Timestamptz{})
)

// inputPropertiesForMethod inspects the trailing payload argument of a
// create/update service method and returns JSON-schema properties for its
// exported JSON fields. Methods taking map[string]any (or no valid payload
// struct) return nil — there is no typed contract to reflect.
func inputPropertiesForMethod(svc reflect.Value, methodName string, hitlClamped bool) map[string]any {
	if methodName == "" {
		return nil
	}

	m := svc.MethodByName(methodName)
	if !m.IsValid() || m.Type().NumIn() == 0 {
		return nil
	}

	t := m.Type().In(m.Type().NumIn() - 1)
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t == schemaUUIDType {
		return nil
	}

	return schemaPropertiesForStruct(t, hitlClamped, 0)
}

// schemaPropertiesForStruct maps exported struct fields to JSON schema
// properties using the same encoding/json names mapToStruct will accept.
// System-owned identifiers/timestamps are hidden because tool_id or the
// database owns them; HITL-clamped publication controls are hidden because
// the writer wrapper deliberately strips or overwrites them.
func schemaPropertiesForStruct(t reflect.Type, hitlClamped bool, depth int) map[string]any {
	if depth > 4 {
		return nil
	}

	props := make(map[string]any)

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" { // unexported
			continue
		}

		name := f.Name
		if tag := f.Tag.Get("json"); tag != "" {
			first := tag
			if comma := strings.IndexByte(first, ','); comma >= 0 {
				first = first[:comma]
			}
			if first == "-" {
				continue
			}
			if first != "" {
				name = first
			}
		}

		if genericWriterSystemField(name) || (hitlClamped && hitlClampedSchemaField(name)) {
			continue
		}

		props[name] = schemaForType(f.Type, depth+1)
	}

	if len(props) == 0 {
		return nil
	}

	return props
}

func genericWriterSystemField(name string) bool {
	switch name {
	case "id", "created_at", "updated_at", "hitl_reviewed_by", "hitl_reviewed_at":
		return true
	}
	return false
}

func hitlClampedSchemaField(name string) bool {
	switch name {
	case "status", "is_active", "ai_generated":
		return true
	}
	return false
}

func schemaForType(t reflect.Type, depth int) map[string]any {
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	// Database/JSON scalar wrappers before kind switches — several are
	// structs or []byte aliases whose kind alone would be misleading.
	switch t {
	case schemaUUIDType:
		return map[string]any{"type": "string", "format": "uuid"}
	case schemaTimeType, schemaTimestampType, schemaTimestamptzTyp:
		return map[string]any{"type": "string", "format": "date-time"}
	case schemaDateType:
		return map[string]any{"type": "string", "format": "date"}
	case schemaTextType:
		return map[string]any{"type": "string"}
	case schemaBoolType:
		return map[string]any{"type": "boolean"}
	case schemaInt2Type, schemaInt4Type, schemaInt8Type:
		return map[string]any{"type": "integer"}
	case schemaFloat4Type, schemaFloat8Type, schemaNumericType:
		return map[string]any{"type": "number"}
	case schemaRawMessageType:
		return map[string]any{"type": "object", "additionalProperties": true}
	}

	switch t.Kind() {
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string"}
		}
		return map[string]any{"type": "array", "items": schemaForType(t.Elem(), depth+1)}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": true}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		props := schemaPropertiesForStruct(t, false, depth+1)
		out := map[string]any{"type": "object", "additionalProperties": true}
		if props != nil {
			out["properties"] = props
		}
		return out
	default:
		return map[string]any{}
	}
}

func copyStringAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if nested, ok := v.(map[string]any); ok {
			out[k] = copyStringAnyMap(nested)
		} else {
			out[k] = v
		}
	}
	return out
}

// fillMissingSchemaKeys recursively adds keys present in patch but absent in
// dst. Existing seed text (descriptions, required arrays, additionalProperties)
// stays authoritative; reflection only fills structure the seed omitted.
func fillMissingSchemaKeys(dst, patch map[string]any) {
	for k, v := range patch {
		patchMap, patchIsMap := v.(map[string]any)
		if existing, ok := dst[k]; ok {
			dstMap, dstIsMap := existing.(map[string]any)
			if patchIsMap && dstIsMap {
				fillMissingSchemaKeys(dstMap, patchMap)
			}
			continue
		}
		if patchIsMap {
			dst[k] = copyStringAnyMap(patchMap)
		} else {
			dst[k] = v
		}
	}
}
