package transformer_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/looplj/axonhub/llm/httpclient"
	"github.com/looplj/axonhub/llm/transformer/gemini"
	"github.com/looplj/axonhub/llm/transformer/openai/responses"
)

func TestResponsesToGeminiMCPToolOutput(t *testing.T) {
	tests := []struct {
		name   string
		output any
		want   string
		parts  int
	}{
		{
			name: "multi-block file read",
			output: []map[string]string{
				{"type": "input_text", "text": "Wall time: 0.1 seconds\nOutput:"},
				{"type": "input_text", "text": "1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)"},
			},
			want:  "Wall time: 0.1 seconds\nOutput:\n1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)",
			parts: 2,
		},
		{
			name: "multi-block tool error",
			output: []map[string]string{
				{"type": "input_text", "text": "Wall time: 0.1 seconds\nOutput:"},
				{"type": "input_text", "text": "failed to deserialize parameters: unknown field '_placeholder'"},
			},
			want:  "Wall time: 0.1 seconds\nOutput:\nfailed to deserialize parameters: unknown field '_placeholder'",
			parts: 2,
		},
		{
			name:   "scalar control",
			output: "GEMINI-MCP-SCALAR",
			want:   "GEMINI-MCP-SCALAR",
		},
	}

	for _, tt := range tests {
		for _, streaming := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", tt.name, streaming), func(t *testing.T) {
				body, err := json.Marshal(map[string]any{
					"model":  "gemini-test",
					"stream": streaming,
					"input": []map[string]any{
						{"type": "message", "role": "user", "content": "Read the fixture."},
						{
							"type": "function_call", "call_id": "call_mcp_read",
							"namespace": "mcp__fastctx", "name": "read",
							"arguments": `{"file_path":"C:/fixture.txt"}`,
						},
						{"type": "function_call_output", "call_id": "call_mcp_read", "output": tt.output},
					},
					"tools": []map[string]any{
						{
							"type": "namespace", "name": "mcp__fastctx",
							"tools": []map[string]any{
								{
									"type": "function", "name": "read",
									"parameters": map[string]any{
										"type": "object",
										"properties": map[string]any{
											"file_path": map[string]any{"type": "string"},
										},
									},
								},
							},
						},
					},
				})
				require.NoError(t, err)

				inbound := responses.NewInboundTransformer()
				req, err := inbound.TransformRequest(t.Context(), &httpclient.Request{Body: body})
				require.NoError(t, err)
				require.Len(t, req.Messages, 3)
				toolMessage := req.Messages[2]
				require.Equal(t, "tool", toolMessage.Role)
				require.Len(t, toolMessage.Content.MultipleContent, tt.parts)
				if tt.parts > 0 {
					require.Nil(t, toolMessage.Content.Content, "the real MCP path uses multipart text, not a scalar")
				}

				outbound, err := gemini.NewOutboundTransformer("https://example.com", "test")
				require.NoError(t, err)
				wire, err := outbound.TransformRequest(t.Context(), req)
				require.NoError(t, err)

				var providerRequest gemini.GenerateContentRequest
				require.NoError(t, json.Unmarshal(wire.Body, &providerRequest))
				var results []*gemini.FunctionResponse
				for _, content := range providerRequest.Contents {
					for _, part := range content.Parts {
						if part.FunctionResponse != nil {
							results = append(results, part.FunctionResponse)
						}
					}
				}
				require.Len(t, results, 1)
				require.Equal(t, "call_mcp_read", results[0].ID)
				require.Equal(t, "mcp__fastctx__read", results[0].Name)
				require.Equal(t, map[string]any{"result": tt.want}, results[0].Response)
			})
		}
	}
}
