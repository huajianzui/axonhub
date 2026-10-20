package gemini

import (
	"testing"

	"github.com/samber/lo"
	"github.com/stretchr/testify/require"

	"github.com/looplj/axonhub/llm"
)

func TestToolResultTextRepresentations(t *testing.T) {
	tests := []struct {
		name    string
		content llm.MessageContent
		want    map[string]any
	}{
		{
			name:    "scalar text",
			content: llm.MessageContent{Content: lo.ToPtr("file contents")},
			want:    map[string]any{"result": "file contents"},
		},
		{
			name:    "scalar JSON object",
			content: llm.MessageContent{Content: lo.ToPtr(`{"status":"ok","count":2}`)},
			want:    map[string]any{"status": "ok", "count": float64(2)},
		},
		{
			name:    "scalar JSON array",
			content: llm.MessageContent{Content: lo.ToPtr(`["a","b"]`)},
			want:    map[string]any{"result": `["a","b"]`},
		},
		{
			name:    "scalar JSON null",
			content: llm.MessageContent{Content: lo.ToPtr("null")},
			want:    map[string]any{"result": "null"},
		},
		{
			name: "MCP metadata and file content",
			content: llm.MessageContent{MultipleContent: []llm.MessageContentPart{
				{Type: "text", Text: lo.ToPtr("Wall time: 0.1 seconds\nOutput:")},
				{Type: "text", Text: lo.ToPtr("1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)")},
			}},
			want: map[string]any{
				"result": "Wall time: 0.1 seconds\nOutput:\n1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)",
			},
		},
		{
			name: "MCP error text",
			content: llm.MessageContent{MultipleContent: []llm.MessageContentPart{
				{Type: "text", Text: lo.ToPtr("Output:")},
				{Type: "text", Text: lo.ToPtr("This pattern can match empty (zero-width). Set max_replacements, then retry.")},
			}},
			want: map[string]any{
				"result": "Output:\nThis pattern can match empty (zero-width). Set max_replacements, then retry.",
			},
		},
		{
			name: "nil text does not drop subsequent parts",
			content: llm.MessageContent{MultipleContent: []llm.MessageContentPart{
				{Type: "text"},
				{Type: "text", Text: lo.ToPtr("first\nline")},
				{Type: "text", Text: lo.ToPtr("")},
				{Type: "text", Text: lo.ToPtr("last")},
			}},
			want: map[string]any{"result": "first\nline\n\nlast"},
		},
		{
			name: "multipart JSON object",
			content: llm.MessageContent{MultipleContent: []llm.MessageContentPart{
				{Type: "text", Text: lo.ToPtr(`{"status":"ok",`)},
				{Type: "text", Text: lo.ToPtr(`"count":2}`)},
			}},
			want: map[string]any{"status": "ok", "count": float64(2)},
		},
		{
			name: "multipart takes precedence over scalar",
			content: llm.MessageContent{
				Content: lo.ToPtr("stale scalar"),
				MultipleContent: []llm.MessageContentPart{
					{Type: "text", Text: lo.ToPtr("current")},
					{Type: "text", Text: lo.ToPtr("result")},
				},
			},
			want: map[string]any{"result": "current\nresult"},
		},
		{
			name:    "empty content",
			content: llm.MessageContent{},
			want:    map[string]any{"result": ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := convertLLMToolResultToGeminiContent(&llm.Message{
				Role:         "tool",
				Content:      tt.content,
				ToolCallID:   lo.ToPtr("call_mcp_read"),
				ToolCallName: lo.ToPtr("mcp__fastctx__read"),
			}, nil)

			require.Equal(t, "user", content.Role)
			require.Len(t, content.Parts, 1)
			result := content.Parts[0].FunctionResponse
			require.NotNil(t, result)
			require.Equal(t, "call_mcp_read", result.ID)
			require.Equal(t, "mcp__fastctx__read", result.Name)
			require.Equal(t, tt.want, result.Response)
		})
	}
}
