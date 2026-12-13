package codex

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLAlphaSearch(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeCodex,
			ChannelBaseUrl: "https://chatgpt.com",
		},
		RelayMode: relayconstant.RelayModeAlphaSearch,
	}

	url, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://chatgpt.com/backend-api/codex/alpha/search", url)
}

// The Codex backend rejects these fields, so the adaptor clears them rather
// than forwarding what the client sent.
func TestConvertOpenAIResponsesRequestDropsUnsupportedFields(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponses,
	}

	converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model:                "gpt-6.3-astra",
		Input:                json.RawMessage(`"hello"`),
		MaxOutputTokens:      lo.ToPtr(uint(128)),
		Temperature:          lo.ToPtr(1.0),
		TopP:                 lo.ToPtr(0.9),
		FrequencyPenalty:     json.RawMessage(`1.5`),
		PresencePenalty:      json.RawMessage(`1.5`),
		PromptCacheKey:       json.RawMessage(`"cache-key-1"`),
		PromptCacheRetention: json.RawMessage(`"24h"`),
		PromptCacheOptions:   json.RawMessage(`{"retention":"24h"}`),
		Stream:               lo.ToPtr(true),
	})
	require.NoError(t, err)

	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.Nil(t, request.MaxOutputTokens)
	assert.Nil(t, request.Temperature)
	assert.Nil(t, request.TopP)
	assert.Nil(t, request.FrequencyPenalty)
	assert.Nil(t, request.PresencePenalty)
	assert.Nil(t, request.PromptCacheRetention)
	assert.Nil(t, request.PromptCacheOptions)
	assert.JSONEq(t, `"cache-key-1"`, string(request.PromptCacheKey))
	assert.Equal(t, json.RawMessage(`"hello"`), request.Input)
	assert.False(t, adaptor.forcedStream)
}

func TestConvertOpenAIResponsesRequestNormalizesSystemRoleAndCacheMarkers(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponses,
	}

	reasoningItem := `{"type":"reasoning","id":"rs_123","summary":[],"encrypted_content":"enc_abc"}`
	funcCallItem := `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"a\"}"}`
	itemRef := `{"type":"item_reference","id":"item_99"}`
	compactionItem := `{"type":"compaction","encrypted_content":"cmp_xyz"}`

	rawInput := `[` + strings.Join([]string{
		`{"type":"message","role":"system","content":[{"type":"input_text","text":"sys 1","prompt_cache_breakpoint":{"mode":"explicit"},"cache_control":{"type":"ephemeral"}}]}`,
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi","prompt_cache_breakpoint":{"mode":"explicit"}}]}`,
		reasoningItem,
		funcCallItem,
		`{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"res","prompt_cache_breakpoint":{"mode":"explicit"}}]}`,
		`{"role":"system","content":"mid-stream system","cache_control":{"type":"ephemeral"}}`,
		itemRef,
		compactionItem,
	}, ",") + `]`

	converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model:  "gpt-6.3-astra",
		Input:  json.RawMessage(rawInput),
		Stream: lo.ToPtr(true),
	})
	require.NoError(t, err)

	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)

	var items []json.RawMessage
	require.NoError(t, json.Unmarshal(request.Input, &items))
	require.Len(t, items, 8)

	// Item 0: system -> developer, cache markers stripped
	assert.JSONEq(t, `{"type":"message","role":"developer","content":[{"type":"input_text","text":"sys 1"}]}`, string(items[0]))
	// Item 1: user content cache marker stripped
	assert.JSONEq(t, `{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`, string(items[1]))
	// Item 2 & 3: reasoning and function_call preserved byte-for-byte
	assert.Equal(t, reasoningItem, string(items[2]))
	assert.Equal(t, funcCallItem, string(items[3]))
	// Item 4: function_call_output nested output cache marker stripped
	assert.JSONEq(t, `{"type":"function_call_output","call_id":"call_1","output":[{"type":"input_text","text":"res"}]}`, string(items[4]))
	// Item 5: non-leading system with omitted type & string content stays in place as developer
	assert.JSONEq(t, `{"role":"developer","content":"mid-stream system"}`, string(items[5]))
	// Item 6 & 7: item_reference and compaction preserved byte-for-byte
	assert.Equal(t, itemRef, string(items[6]))
	assert.Equal(t, compactionItem, string(items[7]))
}

func TestConvertOpenAIResponsesRequestSkipsParsingCleanInput(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponses,
	}

	// Non-compact spacing verifies the fast-path returned the original bytes untouched.
	cleanInput := json.RawMessage(`[ { "type": "message", "role": "developer", "content": "ok" } ]`)
	converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model:  "gpt-6.3-astra",
		Input:  cleanInput,
		Stream: lo.ToPtr(true),
	})
	require.NoError(t, err)

	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.Equal(t, cleanInput, request.Input)
}

func TestConvertOpenAIResponsesRequestCompactNormalizesWithoutForcingStream(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex},
		RelayMode:   relayconstant.RelayModeResponsesCompact,
	}

	converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
		Model:                "gpt-6.3-astra",
		Input:                json.RawMessage(`[{"type":"message","role":"system","content":[{"type":"input_text","text":"sys","prompt_cache_breakpoint":{"mode":"explicit"}}]}]`),
		PromptCacheRetention: json.RawMessage(`"24h"`),
		PromptCacheOptions:   json.RawMessage(`{"retention":"24h"}`),
	})
	require.NoError(t, err)

	request, ok := converted.(dto.OpenAIResponsesRequest)
	require.True(t, ok)
	assert.Nil(t, request.Stream)
	assert.Nil(t, request.Store)
	assert.Nil(t, request.PromptCacheRetention)
	assert.Nil(t, request.PromptCacheOptions)
	assert.False(t, adaptor.forcedStream)
	assert.JSONEq(t, `[{"type":"message","role":"developer","content":[{"type":"input_text","text":"sys"}]}]`, string(request.Input))
}

func TestConvertOpenAIResponsesRequestForcesStreamForNonStreamingClients(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream *bool
	}{
		{name: "nil stream", stream: nil},
		{name: "false stream", stream: lo.ToPtr(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adaptor := &Adaptor{}
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType: constant.ChannelTypeCodex,
					ApiKey:      `{"access_token":"tok_1","account_id":"acc_1"}`,
				},
				RelayMode: relayconstant.RelayModeResponses,
				IsStream:  false,
			}

			converted, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{
				Model:  "gpt-6.3-astra",
				Input:  json.RawMessage(`"summarize"`),
				Stream: tc.stream,
			})
			require.NoError(t, err)

			request, ok := converted.(dto.OpenAIResponsesRequest)
			require.True(t, ok)
			require.NotNil(t, request.Stream)
			assert.True(t, *request.Stream)
			assert.True(t, adaptor.forcedStream)
			assert.False(t, info.IsStream)

			oldMode := gin.Mode()
			gin.SetMode(gin.TestMode)
			t.Cleanup(func() { gin.SetMode(oldMode) })

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Request.Header.Set("Content-Type", "application/json; charset=utf-8")
			c.Request.Header.Set("Accept", "application/json")

			headers := make(http.Header)
			require.NoError(t, adaptor.SetupRequestHeader(c, &headers, info))
			assert.Equal(t, "application/json", headers.Get("Content-Type"))
			assert.Equal(t, "text/event-stream", headers.Get("Accept"))
		})
	}
}

func TestDoResponseBuffersForcedSSEForNonStreamingClient(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	adaptor := &Adaptor{forcedStream: true}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-6.3-astra",
		},
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    false,
	}

	sseBody := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"Summary OK"}`,
		`data: {"type":"response.completed","response":{"id":"resp_123","object":"response","model":"gpt-6.3-astra","status":"completed","output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc_reasoning_payload"},{"type":"message","id":"msg_1","role":"assistant","phase":"final_answer","status":"completed","content":[{"type":"output_text","text":"Summary OK"}]}],"usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":80},"output_tokens":15,"total_tokens":135}}}`,
		`data: [DONE]`,
		``,
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
		Body:       io.NopCloser(strings.NewReader(sseBody)),
	}

	rawUsage, apiErr := adaptor.DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	usage, ok := rawUsage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, 120, usage.PromptTokens)
	assert.Equal(t, 80, usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 15, usage.CompletionTokens)
	assert.Equal(t, 135, usage.TotalTokens)

	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	got := recorder.Body.String()
	assert.NotContains(t, got, "data:")
	assert.Contains(t, got, `"id":"resp_123"`)
	assert.Contains(t, got, `"encrypted_content":"enc_reasoning_payload"`)
	assert.Contains(t, got, `"phase":"final_answer"`)

	var parsed dto.OpenAIResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(got), &parsed))
	assert.Equal(t, "resp_123", parsed.ID)
	assert.Equal(t, "gpt-6.3-astra", parsed.Model)
	require.Len(t, parsed.Output, 2)
}

func TestDoResponseBuffersForcedSSESupplementsEmptyOutputFromItemDone(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	adaptor := &Adaptor{forcedStream: true}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-6.3-astra",
		},
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    false,
	}

	sseBody := strings.Join([]string{
		`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"Done"}]}}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"enc_keep"}}`,
		`data: {"type":"response.completed","response":{"id":"resp_456","object":"response","model":"gpt-6.3-astra","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
		``,
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sseBody)),
	}

	rawUsage, apiErr := adaptor.DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	usage, ok := rawUsage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, 15, usage.TotalTokens)

	var body struct {
		ID     string            `json:"id"`
		Output []json.RawMessage `json:"output"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.Equal(t, "resp_456", body.ID)
	require.Len(t, body.Output, 2)
	assert.Contains(t, string(body.Output[0]), `"encrypted_content":"enc_keep"`)
	assert.Contains(t, string(body.Output[1]), `"phase":"final_answer"`)
}

func TestDoResponseBuffersForcedSSETruncatedEOFReturnsError(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	adaptor := &Adaptor{forcedStream: true}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-6.3-astra",
		},
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    false,
	}

	sseBody := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sseBody)),
	}

	_, apiErr := adaptor.DoResponse(c, resp, info)
	require.NotNil(t, apiErr)
	assert.Empty(t, recorder.Body.String())
}

func TestDoResponseBuffersForcedSSETopLevelErrorReturnsError(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	adaptor := &Adaptor{forcedStream: true}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-6.3-astra",
		},
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    false,
	}

	sseBody := "data: {\"type\":\"error\",\"error\":{\"type\":\"server_error\",\"code\":\"upstream_err\",\"message\":\"boom\"}}\n\n"
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sseBody)),
	}

	_, apiErr := adaptor.DoResponse(c, resp, info)
	require.NotNil(t, apiErr)
	assert.Contains(t, apiErr.Error(), "boom")
	assert.Empty(t, recorder.Body.String())
}

func TestDoResponseBuffersForcedSSEFailureReturnsError(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	adaptor := &Adaptor{forcedStream: true}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-6.3-astra",
		},
		RelayMode:   relayconstant.RelayModeResponses,
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    false,
	}

	sseBody := strings.Join([]string{
		`data: {"type":"response.failed","response":{"id":"resp_fail","status":"failed","error":{"code":"server_error","message":"upstream failed","type":"server_error"}}}`,
		``,
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(sseBody)),
	}

	_, apiErr := adaptor.DoResponse(c, resp, info)
	require.NotNil(t, apiErr)
}
