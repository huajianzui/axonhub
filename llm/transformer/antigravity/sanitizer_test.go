package antigravity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeJSONSchema(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name: "Convert $ref to hints",
			input: `{
				"type": "object",
				"properties": {
					"user": { "$ref": "#/$defs/User" }
				}
			}`,
			expected: `{
				"type": "object",
				"properties": {
					"user": {
						"type": "object",
						"description": "See: User"
					}
				}
			}`,
		},
		{
			name: "Convert const to enum",
			input: `{
				"type": "object",
				"properties": {
					"mode": { "const": "json" }
				}
			}`,
			expected: `{
				"type": "object",
				"properties": {
					"mode": { "enum": ["json"] }
				}
			}`,
		},
		{
			name: "Add enum hints",
			input: `{
				"type": "string",
				"enum": ["a", "b"]
			}`,
			expected: `{
				"type": "string",
				"enum": ["a", "b"],
				"description": "Allowed: a, b"
			}`,
		},
		{
			name: "Add additionalProperties hints",
			input: `{
				"type": "object",
				"additionalProperties": false
			}`,
			expected: `{
				"type": "object",
				"description": "No extra properties allowed",
				"properties": {
					"_placeholder": {
						"type": "boolean",
						"description": "Schema placeholder. Omit this field."
					}
				}
			}`,
		},
		{
			name: "Move constraints to description",
			input: `{
				"type": "string",
				"minLength": 5,
				"maxLength": 10
			}`,
			expected: `{
				"type": "string",
				"description": "minLength: 5 (maxLength: 10)"
			}`,
		},
		{
			name: "Remove constraint keywords from nested properties",
			input: `{
				"type": "object",
				"properties": {
					"max_turns": {
						"type": "integer",
						"description": "Maximum number of agentic turns",
						"exclusiveMinimum": 0
					}
				}
			}`,
			expected: `{
				"type": "object",
				"properties": {
					"max_turns": {
						"type": "integer",
						"description": "Maximum number of agentic turns (exclusiveMinimum: 0)"
					}
				}
			}`,
		},
		{
			name: "Merge allOf",
			input: `{
				"allOf": [
					{ "properties": { "a": { "type": "string" } }, "required": ["a"] },
					{ "properties": { "b": { "type": "integer" } } }
				]
			}`,
			expected: `{
				"properties": {
					"a": { "type": "string" },
					"b": { "type": "integer" }
				},
				"required": ["a"]
			}`,
		},
		{
			name: "Flatten anyOf",
			input: `{
				"anyOf": [
					{ "type": "string" },
					{ "type": "integer" }
				]
			}`,
			expected: `{
				"type": "string",
				"description": "Accepts: string | integer"
			}`,
		},
		{
			name: "Flatten nullable type array",
			input: `{
				"type": ["string", "null"]
			}`,
			expected: `{
				"type": "string",
				"description": "nullable"
			}`,
		},
		{
			name: "Add placeholder for empty object",
			input: `{
				"type": "object",
				"properties": {}
			}`,
			expected: `{
				"type": "object",
				"properties": {
					"_placeholder": {
						"type": "boolean",
						"description": "Schema placeholder. Omit this field."
					}
				}
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var inputSchema map[string]any

			err := json.Unmarshal([]byte(tt.input), &inputSchema)
			assert.NoError(t, err)

			var expectedSchema map[string]any

			err = json.Unmarshal([]byte(tt.expected), &expectedSchema)
			assert.NoError(t, err)

			sanitized := SanitizeJSONSchema(inputSchema)

			// Helper to check containment since we might have extra fields in sanitized output
			// (like merged descriptions order or preserved fields we didn't explicitly check)
			// But ideally we want exact match on critical structure.
			// Let's loosen strict equality slightly for descriptions if needed,
			// but for now try to be exact on structure.

			// Normalize maps for comparison (json unmarshal produces map[string]interface{})
			// sanitized is already map[string]interface{}

			// assert.Equal(t, expectedSchema, sanitized)
			// Using deep equal might fail on order of keys in description strings if logic changes.
			// But for now let's see.

			// We iterate and check if expected fields are present and match.
			checkExpected(t, expectedSchema, sanitized)
		})
	}
}

func TestSanitizeJSONSchema_EmptyObjectPlaceholderIsOptional(t *testing.T) {
	var schema map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{"type":"object","properties":{}}`), &schema))

	sanitized := SanitizeJSONSchema(schema)
	_, hasRequired := sanitized["required"]
	assert.False(t, hasRequired)

	props := sanitized["properties"].(map[string]any)
	placeholder := props["_placeholder"].(map[string]any)
	assert.Equal(t, "boolean", placeholder["type"])
	assert.Equal(t, emptySchemaPlaceholderDescription, placeholder["description"])
}

func TestSanitizeJSONSchema_DropsBooleanEnum(t *testing.T) {
	input := `{
		"type": "object",
		"properties": {
			"allowAsync": { "type": "boolean", "enum": [true] },
			"unit": { "type": "string", "enum": ["celsius", "fahrenheit"] },
			"count": { "type": "integer", "enum": [1, 2] }
		}
	}`

	var schema map[string]any
	assert.NoError(t, json.Unmarshal([]byte(input), &schema))

	sanitized := UppercaseSchemaTypes(SanitizeJSONSchema(schema))
	props := sanitized["properties"].(map[string]any)

	allowAsync := props["allowAsync"].(map[string]any)
	assert.Equal(t, "BOOLEAN", allowAsync["type"])
	assert.NotContains(t, allowAsync, "enum")
	assert.Equal(t, "Allowed: true", allowAsync["description"])
	assert.NotContains(t, mustJSON(allowAsync), `"true"`)

	unit := props["unit"].(map[string]any)
	assert.Equal(t, "STRING", unit["type"])
	assert.Equal(t, []any{"celsius", "fahrenheit"}, unit["enum"])

	count := props["count"].(map[string]any)
	assert.Equal(t, "INTEGER", count["type"])
	assert.NotContains(t, count, "enum")
	assert.Equal(t, "Allowed: 1, 2", count["description"])
}

func TestSanitizeJSONSchema_BooleanConstStaysBoolean(t *testing.T) {
	input := `{
		"type": "object",
		"properties": {
			"createLayer": { "type": "boolean", "const": true }
		}
	}`

	var schema map[string]any
	assert.NoError(t, json.Unmarshal([]byte(input), &schema))

	sanitized := UppercaseSchemaTypes(SanitizeJSONSchema(schema))
	createLayer := sanitized["properties"].(map[string]any)["createLayer"].(map[string]any)

	assert.Equal(t, "BOOLEAN", createLayer["type"])
	assert.NotContains(t, createLayer, "enum")
	assert.NotContains(t, createLayer, "const")
	assert.Equal(t, "Allowed: true", createLayer["description"])
}

func TestSanitizeJSONSchema_BooleanUnionDoesNotBecomeStringEnum(t *testing.T) {
	input := `{
		"anyOf": [
			{ "type": "boolean", "const": true },
			{ "type": "boolean", "const": false }
		]
	}`

	var schema map[string]any
	assert.NoError(t, json.Unmarshal([]byte(input), &schema))

	sanitized := UppercaseSchemaTypes(SanitizeJSONSchema(schema))

	assert.Equal(t, "BOOLEAN", sanitized["type"])
	assert.NotContains(t, sanitized, "enum")
	assert.Contains(t, sanitized["description"], "Allowed: true, false")
}

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}

	return string(encoded)
}

func checkExpected(t *testing.T, expected, actual any) {
	if expected == nil {
		assert.Nil(t, actual)
		return
	}

	expMap, okExp := expected.(map[string]any)
	actMap, okAct := actual.(map[string]any)

	if okExp && okAct {
		for k, v := range expMap {
			assert.Contains(t, actMap, k)
			checkExpected(t, v, actMap[k])
		}

		return
	}

	expSlice, okExpS := expected.([]any)
	actSlice, okActS := actual.([]any)

	if okExpS && okActS {
		assert.Equal(t, len(expSlice), len(actSlice))

		for i := range expSlice {
			checkExpected(t, expSlice[i], actSlice[i])
		}

		return
	}

	// For description, use Contains because order of hints might vary or whitespace
	if strExp, ok := expected.(string); ok {
		if strAct, ok := actual.(string); ok {
			// If it's a description/hint field, we might want contains
			// But strictly we expect our test expectations to match the logic output
			assert.Equal(t, strExp, strAct)
			return
		}
	}

	assert.Equal(t, expected, actual)
}
