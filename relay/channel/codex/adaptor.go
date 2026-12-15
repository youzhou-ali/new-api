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
	"sync"
	"time"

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

const (
	codexDefaultOriginator = "codex-tui"
	codexDefaultUserAgent  = "codex-tui/0.154.0 (Mac OS 15.0; arm64) iTerm.app/3.6.11 (codex-tui; 0.154.0)"

	codexTurnStateCacheTTL        = 30 * time.Minute
	codexTurnStateCacheMaxEntries = 4096
)

type codexTurnStateKey struct {
	channelID  int
	sessionKey string
}

type codexTurnStateEntry struct {
	value     string
	expiresAt time.Time
}

type codexTurnStateStore struct {
	mu      sync.Mutex
	entries map[codexTurnStateKey]codexTurnStateEntry
	now     func() time.Time
}

func newCodexTurnStateStore(nowFn func() time.Time) *codexTurnStateStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &codexTurnStateStore{
		entries: make(map[codexTurnStateKey]codexTurnStateEntry),
		now:     nowFn,
	}
}

func (s *codexTurnStateStore) get(channelID int, sessionKey string) string {
	if s == nil || channelID <= 0 || sessionKey == "" {
		return ""
	}
	now := s.now()
	key := codexTurnStateKey{channelID: channelID, sessionKey: sessionKey}

	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok {
		return ""
	}
	if !entry.expiresAt.After(now) {
		delete(s.entries, key)
		return ""
	}
	entry.expiresAt = now.Add(codexTurnStateCacheTTL)
	s.entries[key] = entry
	return entry.value
}

func (s *codexTurnStateStore) set(channelID int, sessionKey, value string) {
	if s == nil || channelID <= 0 || sessionKey == "" || value == "" {
		return
	}
	now := s.now()
	key := codexTurnStateKey{channelID: channelID, sessionKey: sessionKey}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.entries[key]; !exists && len(s.entries) >= codexTurnStateCacheMaxEntries {
		var oldestKey codexTurnStateKey
		var oldestTime time.Time
		hasOldest := false
		for k, v := range s.entries {
			if !v.expiresAt.After(now) {
				delete(s.entries, k)
				continue
			}
			if !hasOldest || v.expiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.expiresAt
				hasOldest = true
			}
		}
		if len(s.entries) >= codexTurnStateCacheMaxEntries && hasOldest {
			delete(s.entries, oldestKey)
		}
	}
	s.entries[key] = codexTurnStateEntry{
		value:     value,
		expiresAt: now.Add(codexTurnStateCacheTTL),
	}
}

func (s *codexTurnStateStore) reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = make(map[codexTurnStateKey]codexTurnStateEntry)
	s.mu.Unlock()
}

var defaultCodexTurnStateStore = newCodexTurnStateStore(time.Now)

type Adaptor struct {
	forcedStream   bool
	promptCacheKey string
	upstreamModel  string
	serviceTier    string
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
	a.promptCacheKey = decodeJSONString(request.PromptCacheKey)
	a.upstreamModel = strings.TrimSpace(request.Model)
	a.serviceTier = strings.TrimSpace(request.ServiceTier)
	isCompact := info != nil && info.RelayMode == relayconstant.RelayModeResponsesCompact

	if info != nil && info.ChannelSetting.SystemPrompt != "" {
		systemPrompt := info.ChannelSetting.SystemPrompt

		if len(request.Instructions) == 0 {
			if b, err := marshalJSONStringNoEscape(systemPrompt); err == nil {
				request.Instructions = b
			} else {
				return nil, err
			}
		} else if info.ChannelSetting.SystemPromptOverride {
			var existing string
			if err := common.Unmarshal(request.Instructions, &existing); err == nil {
				existing = strings.TrimSpace(existing)
				if existing == "" {
					if b, err := marshalJSONStringNoEscape(systemPrompt); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				} else {
					if b, err := marshalJSONStringNoEscape(systemPrompt + "\n" + existing); err == nil {
						request.Instructions = b
					} else {
						return nil, err
					}
				}
			} else {
				if b, err := marshalJSONStringNoEscape(systemPrompt); err == nil {
					request.Instructions = b
				} else {
					return nil, err
				}
			}
		}
	}

	// For GPT-6.2/6.3 on the Codex backend, non-empty top-level `instructions` is
	// appended after `input` and excluded from prefix caching. Move non-empty
	// top-level instructions into a leading `developer` message in `input` for
	// non-compact, non-continuation requests so the prompt stays cacheable.
	if !isCompact && strings.TrimSpace(request.PreviousResponseID) == "" {
		if instr := decodeJSONString(request.Instructions); strings.TrimSpace(instr) != "" {
			movedInput, err := prependCodexInstructionsToInput(request.Input, instr)
			if err != nil {
				return nil, err
			}
			request.Input = movedInput
			request.Instructions = json.RawMessage(`""`)
		}
	}

	// Codex backend requires the `instructions` field to be present on legacy
	// models and accepts an empty string on GPT-6.2/6.3 with full prefix caching.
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

func decodeJSONString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return ""
	}
	return s
}

func marshalJSONStringNoEscape(s string) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func buildCodexTextMessageItem(role, text string) (json.RawMessage, error) {
	encodedText, err := marshalJSONStringNoEscape(text)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(len(encodedText) + 64)
	buf.WriteString(`{"type":"message","role":"`)
	buf.WriteString(role)
	buf.WriteString(`","content":[{"type":"input_text","text":`)
	buf.Write(encodedText)
	buf.WriteString(`}]}`)
	return json.RawMessage(buf.Bytes()), nil
}

func joinJSONRawArray(items []json.RawMessage) json.RawMessage {
	total := 2
	for _, item := range items {
		total += len(item) + 1
	}
	buf := make([]byte, 0, total)
	buf = append(buf, '[')
	for i, item := range items {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, item...)
	}
	buf = append(buf, ']')
	return json.RawMessage(buf)
}

// prependCodexInstructionsToInput inserts top-level instructions as a leading
// developer message (immediately after any leading `additional_tools` items)
// without re-encoding or HTML-escaping existing input items.
func prependCodexInstructionsToInput(rawInput json.RawMessage, instr string) (json.RawMessage, error) {
	devItem, err := buildCodexTextMessageItem("developer", instr)
	if err != nil {
		return nil, err
	}

	trimmed := bytes.TrimSpace(rawInput)
	if len(trimmed) == 0 {
		return joinJSONRawArray([]json.RawMessage{devItem}), nil
	}
	if trimmed[0] == '"' {
		userText := decodeJSONString(trimmed)
		userItem, err := buildCodexTextMessageItem("user", userText)
		if err != nil {
			return nil, err
		}
		return joinJSONRawArray([]json.RawMessage{devItem, userItem}), nil
	}
	if trimmed[0] != '[' {
		return rawInput, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return rawInput, nil
	}

	insertAt := 0
	for insertAt < len(items) && gjson.GetBytes(items[insertAt], "type").String() == "additional_tools" {
		insertAt++
	}

	out := make([]json.RawMessage, 0, len(items)+1)
	out = append(out, items[:insertAt]...)
	out = append(out, devItem)
	out = append(out, items[insertAt:]...)
	return joinJSONRawArray(out), nil
}

// normalizeCodexInput rewrites input[] items in-place using gjson/sjson so key
// order and raw text bytes (including `<`, `>`, `&`) remain byte-stable across
// turns even when clients slide explicit cache breakpoints:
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
		itemBytes := bytes.TrimSpace(itemRaw)
		if len(itemBytes) == 0 || itemBytes[0] != '{' {
			continue
		}

		changed := false

		// Rewrite role:"system" -> role:"developer" for message items (explicit type:"message" or omitted type).
		if roleRes := gjson.GetBytes(itemBytes, "role"); roleRes.Type == gjson.String && roleRes.String() == "system" {
			typeRes := gjson.GetBytes(itemBytes, "type")
			if !typeRes.Exists() || typeRes.String() == "" || typeRes.String() == "message" {
				updated, err := sjson.SetRawBytes(itemBytes, "role", []byte(`"developer"`))
				if err != nil {
					return nil, err
				}
				itemBytes = updated
				changed = true
			}
		}

		var stripped bool
		var err error
		itemBytes, stripped, err = stripUnsupportedCacheFieldsInPlace(itemBytes)
		if err != nil {
			return nil, err
		}
		if stripped {
			changed = true
		}

		if changed {
			items[i] = json.RawMessage(itemBytes)
			anyChanged = true
		}
	}

	if !anyChanged {
		return raw, nil
	}
	return joinJSONRawArray(items), nil
}

var unsupportedCodexCacheKeys = []string{"prompt_cache_breakpoint", "cache_control"}

func stripUnsupportedCacheFieldsInPlace(itemBytes []byte) ([]byte, bool, error) {
	changed := false
	for _, key := range unsupportedCodexCacheKeys {
		if gjson.GetBytes(itemBytes, key).Exists() {
			updated, err := sjson.DeleteBytes(itemBytes, key)
			if err != nil {
				return nil, false, err
			}
			itemBytes = updated
			changed = true
		}
	}
	for _, nestedKey := range []string{"content", "output"} {
		nested := gjson.GetBytes(itemBytes, nestedKey)
		if !nested.Exists() {
			continue
		}
		switch {
		case nested.IsObject():
			for _, key := range unsupportedCodexCacheKeys {
				if nested.Get(key).Exists() {
					updated, err := sjson.DeleteBytes(itemBytes, nestedKey+"."+key)
					if err != nil {
						return nil, false, err
					}
					itemBytes = updated
					changed = true
				}
			}
		case nested.IsArray():
			for idx, elem := range nested.Array() {
				if !elem.IsObject() {
					continue
				}
				for _, key := range unsupportedCodexCacheKeys {
					if elem.Get(key).Exists() {
						updated, err := sjson.DeleteBytes(itemBytes, fmt.Sprintf("%s.%d.%s", nestedKey, idx, key))
						if err != nil {
							return nil, false, err
						}
						itemBytes = updated
						changed = true
					}
				}
			}
		}
	}
	return itemBytes, changed, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if resp != nil {
		if chID := channelIDFromInfo(info); chID > 0 {
			if turnState := strings.TrimSpace(resp.Header.Get("X-Codex-Turn-State")); turnState != "" {
				if sessionKey := a.resolveSessionKey(c, nil); sessionKey != "" {
					defaultCodexTurnStateStore.set(chID, sessionKey, turnState)
				}
			}
		}
	}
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

	// Current Codex OAuth HTTP no longer negotiates the legacy Responses
	// experiment header; strip it if present instead of injecting it.
	stripLegacyResponsesBetaHeader(*req)

	if req.Get("Originator") == "" && !hasRuntimeHeaderOverride(info, "originator") {
		req.Set("Originator", codexDefaultOriginator)
	}

	// Preserve native Codex client User-Agent, but replace non-Codex SDK UAs
	// (including those copied into RuntimeHeadersOverride by channel-affinity
	// pass_headers) with the canonical Codex TUI UA expected for sticky routing.
	clientUA := ""
	if c != nil && c.Request != nil {
		clientUA = strings.TrimSpace(c.Request.Header.Get("User-Agent"))
	}
	if overrideUA := getRuntimeHeaderOverrideString(info, "user-agent"); overrideUA != "" {
		clientUA = overrideUA
	}
	if isCodexClientUserAgent(clientUA) {
		if req.Get("User-Agent") == "" {
			req.Set("User-Agent", clientUA)
		}
	} else {
		req.Set("User-Agent", codexDefaultUserAgent)
		if info != nil && info.UseRuntimeHeadersOverride && info.RuntimeHeadersOverride != nil {
			delete(info.RuntimeHeadersOverride, "user-agent")
		}
	}

	modelForHint := a.upstreamModel
	if modelForHint == "" && info != nil && info.ChannelMeta != nil {
		modelForHint = strings.TrimSpace(info.UpstreamModelName)
	}
	if modelForHint != "" && req.Get("X-Codex-Routing-Hint") == "" && !hasRuntimeHeaderOverride(info, "x-codex-routing-hint") {
		hint := "model=" + modelForHint
		if a.serviceTier != "" {
			hint += ";tier=" + a.serviceTier
		}
		req.Set("X-Codex-Routing-Hint", hint)
	}

	if sessionKey := a.resolveSessionKey(c, req); sessionKey != "" {
		if req.Get("Session-Id") == "" && !hasRuntimeHeaderOverride(info, "session-id") {
			req.Set("Session-Id", sessionKey)
		}
		if !hasRawHeader(*req, "session_id") && !hasRuntimeHeaderOverride(info, "session_id") {
			(*req)["session_id"] = []string{sessionKey}
		}
		if !hasRawHeader(*req, "conversation_id") && !hasRuntimeHeaderOverride(info, "conversation_id") {
			(*req)["conversation_id"] = []string{sessionKey}
		}
		clientTurnState := ""
		if c != nil && c.Request != nil {
			clientTurnState = strings.TrimSpace(c.Request.Header.Get("X-Codex-Turn-State"))
		}
		if clientTurnState == "" && req.Get("X-Codex-Turn-State") == "" && !hasRuntimeHeaderOverride(info, "x-codex-turn-state") {
			if chID := channelIDFromInfo(info); chID > 0 {
				if cachedTurnState := defaultCodexTurnStateStore.get(chID, sessionKey); cachedTurnState != "" {
					req.Set("X-Codex-Turn-State", cachedTurnState)
				}
			}
		}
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

func channelIDFromInfo(info *relaycommon.RelayInfo) int {
	if info == nil || info.ChannelMeta == nil {
		return 0
	}
	return info.ChannelId
}

func (a *Adaptor) resolveSessionKey(c *gin.Context, req *http.Header) string {
	if key := strings.TrimSpace(a.promptCacheKey); key != "" {
		return key
	}
	if req != nil {
		for _, name := range []string{"Session-Id", "Session_id", "session_id", "conversation_id"} {
			if v := strings.TrimSpace(getHeaderCaseInsensitive(*req, name)); v != "" {
				return v
			}
		}
	}
	if c != nil && c.Request != nil {
		for _, name := range []string{"Session-Id", "Session_id", "session_id", "conversation_id"} {
			if v := strings.TrimSpace(getHeaderCaseInsensitive(c.Request.Header, name)); v != "" {
				return v
			}
		}
	}
	return ""
}

func isCodexClientUserAgent(ua string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(ua)), "codex")
}

func hasRawHeader(h http.Header, target string) bool {
	for k, vals := range h {
		if strings.EqualFold(k, target) {
			for _, v := range vals {
				if strings.TrimSpace(v) != "" {
					return true
				}
			}
		}
	}
	return false
}

func getHeaderCaseInsensitive(h http.Header, target string) string {
	for k, vals := range h {
		if strings.EqualFold(k, target) {
			for _, v := range vals {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func hasRuntimeHeaderOverride(info *relaycommon.RelayInfo, lowerKey string) bool {
	return getRuntimeHeaderOverrideString(info, lowerKey) != ""
}

func getRuntimeHeaderOverrideString(info *relaycommon.RelayInfo, lowerKey string) string {
	if info == nil || !info.UseRuntimeHeadersOverride || info.RuntimeHeadersOverride == nil {
		return ""
	}
	if raw, ok := info.RuntimeHeadersOverride[lowerKey]; ok {
		if s, ok := raw.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func stripLegacyResponsesBetaHeader(h http.Header) {
	if h == nil {
		return
	}
	var kept []string
	found := false
	for k, vals := range h {
		if !strings.EqualFold(strings.TrimSpace(k), "OpenAI-Beta") {
			continue
		}
		found = true
		delete(h, k)
		for _, v := range vals {
			for _, part := range strings.Split(v, ",") {
				token := strings.TrimSpace(part)
				if token == "" || strings.EqualFold(token, "responses=experimental") {
					continue
				}
				kept = append(kept, token)
			}
		}
	}
	if found && len(kept) > 0 {
		h.Set("OpenAI-Beta", strings.Join(kept, ", "))
	}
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
		outputBytes := joinJSONRawArray(ordered)
		if patched, err := sjson.SetRawBytes(finalResponseRaw, "output", outputBytes); err == nil {
			finalResponseRaw = patched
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
			return types.WithOpenAIError(*oaiErr, http.StatusBadGateway).FromUpstream()
		}
	}
	if errRes := gjson.GetBytes(rawData, "error"); errRes.IsObject() {
		var oaiErr types.OpenAIError
		if err := json.Unmarshal([]byte(errRes.Raw), &oaiErr); err == nil && (oaiErr.Type != "" || oaiErr.Message != "") {
			return types.WithOpenAIError(oaiErr, http.StatusBadGateway).FromUpstream()
		}
	}
	if streamResp != nil && (streamResp.Message != "" || streamResp.Code != "") {
		return types.WithOpenAIError(types.OpenAIError{
			Message: streamResp.Message,
			Code:    streamResp.Code,
			Param:   streamResp.Param,
			Type:    "upstream_error",
		}, http.StatusBadGateway).FromUpstream()
	}
	eventType := ""
	if streamResp != nil {
		eventType = streamResp.Type
	}
	return types.NewOpenAIError(fmt.Errorf("codex responses stream error: %s", eventType), types.ErrorCodeBadResponse, http.StatusBadGateway).FromUpstream()
}
