package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type Adaptor struct {
	forcedStream bool
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertClaudeRequest(*gin.Context, *relaycommon.RelayInfo, *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/messages endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("codex channel: endpoint not supported")
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/chat/completions endpoint not supported")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/rerank endpoint not supported")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("codex channel: /v1/embeddings endpoint not supported")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	a.forcedStream = false
	isCompact := info != nil && info.RelayMode == relayconstant.RelayModeResponsesCompact

	if info != nil && info.ChannelSetting.SystemPrompt != "" {
		systemPrompt := info.ChannelSetting.SystemPrompt

		if len(request.Instructions) == 0 {
			if b, err := common.Marshal(systemPrompt); err == nil {
				request.Instructions = b
			} else {
				return nil, err
			}
		} else if info.ChannelSetting.SystemPromptOverride {
			var existing string
			if err := common.Unmarshal(request.Instructions, &existing); err == nil {
				existing = strings.TrimSpace(existing)
				if existing == "" {
					if b, err := common.Marshal(systemPrompt); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				} else {
					if b, err := common.Marshal(systemPrompt + "\n" + existing); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				}
			} else {
				if b, err := common.Marshal(systemPrompt); err == nil {
					request.Instructions = b
				} else {
					return nil, err
				}
			}
		}
	}
	// Codex backend requires the `instructions` field to be present.
	// Keep it consistent with Codex CLI behavior by defaulting to an empty string.
	if len(request.Instructions) == 0 {
		request.Instructions = json.RawMessage(`""`)
	}

	normalizedInput, err := normalizeCodexInput(request.Input)
	if err != nil {
		return nil, err
	}
	request.Input = normalizedInput
	request.PromptCacheRetention = nil
	request.PromptCacheOptions = nil

	if isCompact {
		return request, nil
	}
	// codex: store must be false
	request.Store = json.RawMessage("false")
	// rm unsupported parameters on Codex backend
	request.MaxOutputTokens = nil
	request.Temperature = nil
	request.TopP = nil
	request.FrequencyPenalty = nil
	request.PresencePenalty = nil
	// Codex backend requires stream=true; bridge non-streaming clients by buffering SSE in DoResponse.
	if request.Stream == nil || !*request.Stream {
		stream := true
		request.Stream = &stream
		a.forcedStream = true
	}
	return request, nil
}

// normalizeCodexInput rewrites input[] items for Codex backend compatibility
// while leaving untouched items (e.g. reasoning, function_call, compaction) unmodified:
//   - role:"system" messages are rewritten in-place to role:"developer"
//   - unsupported explicit cache marker fields (prompt_cache_breakpoint, cache_control) are removed
func normalizeCodexInput(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return raw, nil
	}
	if !bytes.Contains(trimmed, []byte(`"system"`)) &&
		!bytes.Contains(trimmed, []byte(`"prompt_cache_breakpoint"`)) &&
		!bytes.Contains(trimmed, []byte(`"cache_control"`)) {
		return raw, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return raw, nil
	}

	anyChanged := false
	for i, itemRaw := range items {
		itemTrimmed := bytes.TrimSpace(itemRaw)
		if len(itemTrimmed) == 0 || itemTrimmed[0] != '{' {
			continue
		}

		var obj map[string]json.RawMessage
		if err := json.Unmarshal(itemTrimmed, &obj); err != nil {
			continue
		}

		changed := false

		// Rewrite role:"system" -> role:"developer" for message items (explicit type:"message" or omitted type).
		if roleRaw, hasRole := obj["role"]; hasRole {
			isMessage := true
			if typeRaw, hasType := obj["type"]; hasType {
				var itemType string
				if err := json.Unmarshal(typeRaw, &itemType); err == nil && itemType != "" && itemType != "message" {
					isMessage = false
				}
			}
			if isMessage {
				var role string
				if err := json.Unmarshal(roleRaw, &role); err == nil && role == "system" {
					obj["role"] = json.RawMessage(`"developer"`)
					changed = true
				}
			}
		}

		if stripUnsupportedCacheFieldsFromMap(obj) {
			changed = true
		}
		for _, nestedKey := range []string{"content", "output"} {
			nestedRaw, ok := obj[nestedKey]
			if !ok {
				continue
			}
			cleaned, nestedChanged, err := stripUnsupportedCacheFields(nestedRaw)
			if err != nil {
				return nil, err
			}
			if nestedChanged {
				obj[nestedKey] = cleaned
				changed = true
			}
		}

		if changed {
			updated, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			items[i] = updated
			anyChanged = true
		}
	}

	if !anyChanged {
		return raw, nil
	}
	return json.Marshal(items)
}

func stripUnsupportedCacheFieldsFromMap(obj map[string]json.RawMessage) bool {
	changed := false
	for _, key := range []string{"prompt_cache_breakpoint", "cache_control"} {
		if _, exists := obj[key]; exists {
			delete(obj, key)
			changed = true
		}
	}
	return changed
}

func stripUnsupportedCacheFields(raw json.RawMessage) (json.RawMessage, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return raw, false, nil
	}
	switch trimmed[0] {
	case '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return raw, false, nil
		}
		if !stripUnsupportedCacheFieldsFromMap(obj) {
			return raw, false, nil
		}
		updated, err := json.Marshal(obj)
		if err != nil {
			return nil, false, err
		}
		return updated, true, nil
	case '[':
		var blocks []json.RawMessage
		if err := json.Unmarshal(trimmed, &blocks); err != nil {
			return raw, false, nil
		}
		anyChanged := false
		for i, blockRaw := range blocks {
			cleaned, changed, err := stripUnsupportedCacheFields(blockRaw)
			if err != nil {
				return nil, false, err
			}
			if changed {
				blocks[i] = cleaned
				anyChanged = true
			}
		}
		if !anyChanged {
			return raw, false, nil
		}
		updated, err := json.Marshal(blocks)
		if err != nil {
			return nil, false, err
		}
		return updated, true, nil
	default:
		return raw, false, nil
	}
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	switch info.RelayMode {
	case relayconstant.RelayModeAlphaSearch:
		// Alpha search responses are handled by relay.AlphaSearchHelper.
		return nil, types.NewError(errors.New("codex channel: alpha search response should be handled by AlphaSearchHelper"), types.ErrorCodeInvalidRequest)
	case relayconstant.RelayModeResponsesCompact:
		return openai.OaiResponsesCompactionHandler(c, resp)
	case relayconstant.RelayModeResponses:
		if info.IsStream {
			return openai.OaiResponsesStreamHandler(c, info, resp)
		}
		if a.forcedStream || (resp != nil && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")) {
			return codexBufferedResponsesStreamHandler(c, info, resp)
		}
		return openai.OaiResponsesHandler(c, info, resp)
	default:
		return nil, types.NewError(errors.New("codex channel: endpoint not supported"), types.ErrorCodeInvalidRequest)
	}
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	var path string
	switch info.RelayMode {
	case relayconstant.RelayModeResponses:
		path = "/backend-api/codex/responses"
	case relayconstant.RelayModeResponsesCompact:
		path = "/backend-api/codex/responses/compact"
	case relayconstant.RelayModeAlphaSearch:
		path = "/backend-api/codex/alpha/search"
	default:
		return "", errors.New("codex channel: only /v1/responses, /v1/responses/compact and /v1/alpha/search are supported")
	}
	return relaycommon.GetFullRequestURL(info.ChannelBaseUrl, path, info.ChannelType), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)

	key := strings.TrimSpace(info.ApiKey)
	if !strings.HasPrefix(key, "{") {
		return errors.New("codex channel: key must be a JSON object")
	}

	oauthKey, err := ParseOAuthKey(key)
	if err != nil {
		return err
	}

	accessToken := strings.TrimSpace(oauthKey.AccessToken)
	accountID := strings.TrimSpace(oauthKey.AccountID)

	if accessToken == "" {
		return errors.New("codex channel: access_token is required")
	}
	if accountID == "" {
		return errors.New("codex channel: account_id is required")
	}

	req.Set("Authorization", "Bearer "+accessToken)
	req.Set("chatgpt-account-id", accountID)

	if req.Get("OpenAI-Beta") == "" {
		req.Set("OpenAI-Beta", "responses=experimental")
	}
	if req.Get("originator") == "" {
		req.Set("originator", "codex_cli_rs")
	}

	// chatgpt.com/backend-api/codex/responses is strict about Content-Type.
	// Clients may omit it or include parameters like `application/json; charset=utf-8`,
	// which can be rejected by the upstream. Force the exact media type.
	req.Set("Content-Type", "application/json")
	if info.IsStream || a.forcedStream {
		req.Set("Accept", "text/event-stream")
	} else if req.Get("Accept") == "" {
		req.Set("Accept", "application/json")
	}

	return nil
}

// codexBufferedResponsesStreamHandler aggregates an upstream Codex SSE stream
// into a single native OpenAI Responses JSON payload for non-streaming clients.
// Raw response JSON is preserved verbatim (keeping id, encrypted_content, phase,
// and unknown fields), accounting uses NewResponsesUsageAccumulator to match
// native Responses billing, and truncated or errored streams fail explicitly.
func codexBufferedResponsesStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(errors.New("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	if info.StreamStatus == nil {
		info.StreamStatus = relaycommon.NewStreamStatus()
	}
	accumulator := service.NewResponsesUsageAccumulator(info)

	var finalResponseRaw []byte
	doneItems := make(map[int]json.RawMessage)
	var doneItemsFallback []json.RawMessage
	var streamErr *types.NewAPIError

	scanner := helper.NewStreamScanner(resp.Body)
	scanner.Split(bufio.ScanLines)
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 5 || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}

		rawData := []byte(data)
		var streamResp dto.ResponsesStreamResponse
		if err := common.Unmarshal(rawData, &streamResp); err != nil {
			streamErr = types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
			break
		}
		accumulator.Observe(&streamResp, rawData)

		switch streamResp.Type {
		case dto.ResponsesOutputTypeItemDone:
			if itemRes := gjson.GetBytes(rawData, "item"); itemRes.Exists() && itemRes.Raw != "" {
				itemCopy := append(json.RawMessage(nil), itemRes.Raw...)
				if streamResp.OutputIndex != nil {
					doneItems[*streamResp.OutputIndex] = itemCopy
				} else {
					doneItemsFallback = append(doneItemsFallback, itemCopy)
				}
			}
		case "response.completed", "response.done", "response.incomplete":
			if respRes := gjson.GetBytes(rawData, "response"); respRes.IsObject() {
				finalResponseRaw = append([]byte(nil), respRes.Raw...)
				if streamResp.Type == "response.incomplete" && !gjson.GetBytes(finalResponseRaw, "status").Exists() {
					if patched, err := sjson.SetBytes(finalResponseRaw, "status", "incomplete"); err == nil {
						finalResponseRaw = patched
					}
				}
			}
		case "error", "response.failed", "response.error":
			streamErr = extractResponsesStreamError(&streamResp, rawData)
		}

		if streamErr != nil || len(finalResponseRaw) > 0 {
			break
		}
	}

	common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, info.StreamStatus)
	info.StreamStatus.RequireTerminal()

	if streamErr != nil {
		return nil, streamErr
	}
	if err := scanner.Err(); err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if len(finalResponseRaw) == 0 {
		return nil, types.NewOpenAIError(
			errors.New("codex responses stream ended without a terminal response event"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}

	outputRes := gjson.GetBytes(finalResponseRaw, "output")
	if (!outputRes.Exists() || !outputRes.IsArray() || len(outputRes.Array()) == 0) && (len(doneItems) > 0 || len(doneItemsFallback) > 0) {
		ordered := make([]json.RawMessage, 0, len(doneItems)+len(doneItemsFallback))
		indices := make([]int, 0, len(doneItems))
		for idx := range doneItems {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			ordered = append(ordered, doneItems[idx])
		}
		ordered = append(ordered, doneItemsFallback...)
		if outputBytes, err := json.Marshal(ordered); err == nil {
			if patched, err := sjson.SetRawBytes(finalResponseRaw, "output", outputBytes); err == nil {
				finalResponseRaw = patched
			}
		}
	}

	if resp.Header != nil {
		resp.Header.Set("Content-Type", "application/json")
	}
	service.IOCopyBytesGracefully(c, resp, finalResponseRaw)
	return accumulator.Finish(), nil
}

func extractResponsesStreamError(streamResp *dto.ResponsesStreamResponse, rawData []byte) *types.NewAPIError {
	if streamResp != nil && streamResp.Response != nil {
		if oaiErr := streamResp.Response.GetOpenAIError(); oaiErr != nil && (oaiErr.Type != "" || oaiErr.Message != "") {
			return types.WithOpenAIError(*oaiErr, http.StatusBadGateway)
		}
	}
	if errRes := gjson.GetBytes(rawData, "error"); errRes.IsObject() {
		var oaiErr types.OpenAIError
		if err := json.Unmarshal([]byte(errRes.Raw), &oaiErr); err == nil && (oaiErr.Type != "" || oaiErr.Message != "") {
			return types.WithOpenAIError(oaiErr, http.StatusBadGateway)
		}
	}
	if streamResp != nil && (streamResp.Message != "" || streamResp.Code != "") {
		return types.WithOpenAIError(types.OpenAIError{
			Message: streamResp.Message,
			Code:    streamResp.Code,
			Param:   streamResp.Param,
			Type:    "upstream_error",
		}, http.StatusBadGateway)
	}
	eventType := ""
	if streamResp != nil {
		eventType = streamResp.Type
	}
	return types.NewOpenAIError(fmt.Errorf("codex responses stream error: %s", eventType), types.ErrorCodeBadResponse, http.StatusBadGateway)
}
