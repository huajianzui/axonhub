package transformer_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/looplj/axonhub/llm/httpclient"
	"github.com/looplj/axonhub/llm/transformer/antigravity"
	"github.com/looplj/axonhub/llm/transformer/gemini"
	"github.com/looplj/axonhub/llm/transformer/openai/responses"
)

// Only the OAuth exchange is stubbed; request conversion uses the real transformers.
type mcpTestOAuthTransport struct{}

func (mcpTestOAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != antigravity.TokenURL {
		return nil, fmt.Errorf("unexpected HTTP request in offline MCP regression: %s", req.URL)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body: io.NopCloser(strings.NewReader(
			`{"access_token":"test-access-token","token_type":"Bearer","expires_in":3600}`,
		)),
	}, nil
}

func TestResponsesToAntigravityMCPToolOutput(t *testing.T) {
	inbound := responses.NewInboundTransformer()
	req, err := inbound.TransformRequest(t.Context(), &httpclient.Request{
		Body: []byte(`{
			"model":"gemini-4-argon-medium",
			"stream":true,
			"input":[
				{"type":"message","role":"user","content":"Read and update the fixture."},
				{"type":"function_call","call_id":"call_read","namespace":"mcp__fastctx","name":"read","arguments":"{}"},
				{"type":"function_call_output","call_id":"call_read","output":[
					{"type":"input_text","text":"Wall time: 0.1 seconds\nOutput:"},
					{"type":"input_text","text":"1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)"}
				]},
				{"type":"function_call","call_id":"call_replace","namespace":"mcp__fastctx","name":"replace","arguments":"{}"},
				{"type":"function_call_output","call_id":"call_replace","output":[
					{"type":"input_text","text":"Output:"},
					{"type":"input_text","text":"This pattern can match empty (zero-width). Set max_replacements, then retry."}
				]}
			],
			"tools":[{"type":"namespace","name":"mcp__fastctx","tools":[
				{"type":"function","name":"read","parameters":{"type":"object","properties":{}}},
				{"type":"function","name":"replace","parameters":{"type":"object","properties":{}}}
			]}]
		}`),
	})
	require.NoError(t, err)

	client := httpclient.NewHttpClientWithClient(&http.Client{Transport: mcpTestOAuthTransport{}})
	outbound, err := antigravity.NewTransformer(antigravity.Config{
		BaseURL: "https://example.com",
		APIKey:  "test-refresh-token|test-project-id",
		Project: "test-project-id",
	}, antigravity.WithHTTPClient(client))
	require.NoError(t, err)
	wire, err := outbound.TransformRequest(t.Context(), req)
	require.NoError(t, err)

	var envelope antigravity.AntigravityEnvelope
	require.NoError(t, json.Unmarshal(wire.Body, &envelope))
	inner, err := json.Marshal(envelope.Request)
	require.NoError(t, err)
	var providerRequest gemini.GenerateContentRequest
	require.NoError(t, json.Unmarshal(inner, &providerRequest))
	results := make(map[string]*gemini.FunctionResponse)
	for _, content := range providerRequest.Contents {
		for _, part := range content.Parts {
			if part.FunctionResponse != nil {
				results[part.FunctionResponse.ID] = part.FunctionResponse
			}
		}
	}

	require.Len(t, results, 2)
	require.Contains(t, results, "call_read")
	require.Contains(t, results, "call_replace")
	require.Equal(t, "mcp__fastctx__read", results["call_read"].Name)
	require.Equal(t, map[string]any{
		"result": "Wall time: 0.1 seconds\nOutput:\n1\tGemini 文件与工具链验证\n2\tGEMINI-MCP-REGRESSION\n(Complete)",
	}, results["call_read"].Response)
	require.Equal(t, "mcp__fastctx__replace", results["call_replace"].Name)
	require.Equal(t, map[string]any{
		"result": "Output:\nThis pattern can match empty (zero-width). Set max_replacements, then retry.",
	}, results["call_replace"].Response)
}
