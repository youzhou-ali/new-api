package router

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaygroundChatRoutesThroughAdvancedCustomChannel(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.UserSession{}, &model.Log{}))
	service.InitHttpClient()

	user := model.User{Username: "playground-user", Group: "default", Quota: 1_000_000}
	user.SetSetting(dto.UserSetting{AcceptUnsetRatioModel: true, BillingPreference: "wallet_only"})
	require.NoError(t, model.DB.Create(&user).Error)
	session, err := service.CreateLoginSession(user.Id, "password", "", "")
	require.NoError(t, err)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"chatcmpl-test","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`, r.URL.Path)
	}))
	t.Cleanup(upstream.Close)

	channel := model.Channel{
		Type: constant.ChannelTypeAdvancedCustom, Name: "playground-upstream", Key: "test-key",
		BaseURL: &upstream.URL, Group: "default", Models: "MiniMax-M3,gpt-4o-mini,gpt-4.1",
	}
	channel.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
		Routes: []dto.AdvancedCustomRoute{
			{IncomingPath: "/v1/chat/completions", UpstreamPath: "/v1/chat/completions", Models: []string{"MiniMax-M3", "gpt-4o-mini"}},
			{IncomingPath: "/pg/chat/completions", UpstreamPath: "/custom-chat", Models: []string{"gpt-4o-mini"}},
			{IncomingPath: "/v1/responses", UpstreamPath: "/v1/responses", Models: []string{"gpt-4.1"}},
		},
	}})
	require.NoError(t, channel.Insert())
	previousMemoryCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = previousMemoryCache })
	model.InitChannelCache()

	engine := gin.New()
	SetRelayRouter(engine)
	for _, tc := range []struct {
		name, model, upstreamPath string
		status                    int
	}{
		{"standard chat route", "MiniMax-M3", "/v1/chat/completions", http.StatusOK},
		{"explicit playground route", "gpt-4o-mini", "/custom-chat", http.StatusOK},
		{"model has no chat route", "gpt-4.1", "", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"model":%q,"group":"default","messages":[{"role":"user","content":"Hello"}]}`, tc.model)
			req := httptest.NewRequest(http.MethodPost, "/pg/chat/completions", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+session.AccessToken)
			req.Header.Set("Content-Type", "application/json")
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			require.Equal(t, tc.status, resp.Code, resp.Body.String())
			if tc.upstreamPath != "" {
				var reply dto.OpenAITextResponse
				require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &reply))
				require.Len(t, reply.Choices, 1)
				assert.Equal(t, tc.upstreamPath, reply.Choices[0].StringContent())
			}
		})
	}
}

func TestListModelsSupportsOpenAIAndGeminiAuthentication(t *testing.T) {
	setupRelayRouterTestDB(t)

	user := model.User{
		Username: "models-user",
		Status:   common.UserStatusEnabled,
		Group:    "default",
		Quota:    100,
	}
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.Token{
		UserId:         user.Id,
		Key:            "modelstestkey",
		Status:         common.TokenStatusEnabled,
		ExpiredTime:    -1,
		UnlimitedQuota: true,
	}).Error)

	engine := gin.New()
	SetRelayRouter(engine)

	tests := []struct {
		name           string
		path           string
		headerName     string
		expectedObject string
		expectedField  string
	}{
		{
			name:           "OpenAI bearer token",
			path:           "/v1/models",
			headerName:     "Authorization",
			expectedObject: "list",
			expectedField:  "data",
		},
		{
			name:          "Gemini API key header",
			path:          "/v1/models",
			headerName:    "x-goog-api-key",
			expectedField: "models",
		},
		{
			name:          "Gemini API key query",
			path:          "/v1/models?key=modelstestkey",
			expectedField: "models",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.headerName != "" {
				value := "modelstestkey"
				if test.headerName == "Authorization" {
					value = "Bearer " + value
				}
				request.Header.Set(test.headerName, value)
			}

			engine.ServeHTTP(recorder, request)

			require.Equal(t, http.StatusOK, recorder.Code)
			var payload map[string]any
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
			assert.Contains(t, payload, test.expectedField)
			assert.NotContains(t, payload, "error")
			if test.expectedObject != "" {
				assert.Equal(t, test.expectedObject, payload["object"])
			}
		})
	}
}

func setupRelayRouterTestDB(t *testing.T) {
	t.Helper()

	gin.SetMode(gin.TestMode)
	originalIsMasterNode := common.IsMasterNode
	originalRedisEnabled := common.RedisEnabled
	originalSQLitePath := common.SQLitePath
	originalMainDatabaseType := common.MainDatabaseType()
	originalLogDatabaseType := common.LogDatabaseType()
	originalSQLDSN, hadSQLDSN := os.LookupEnv("SQL_DSN")

	common.IsMasterNode = false
	common.RedisEnabled = false
	common.SQLitePath = fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, os.Setenv("SQL_DSN", "local"))
	require.NoError(t, model.InitDB())
	model.LOG_DB = model.DB
	require.NoError(t, model.DB.AutoMigrate(&model.User{}, &model.Token{}, &model.Ability{}))

	t.Cleanup(func() {
		if sqlDB, err := model.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
		common.IsMasterNode = originalIsMasterNode
		common.RedisEnabled = originalRedisEnabled
		common.SQLitePath = originalSQLitePath
		common.SetDatabaseTypes(originalMainDatabaseType, originalLogDatabaseType)
		if hadSQLDSN {
			require.NoError(t, os.Setenv("SQL_DSN", originalSQLDSN))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	})
}

func TestMediaEntryRejections(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Log{}))
	user := model.User{Username: "media-requests", Status: common.UserStatusEnabled, Group: "default", Quota: 100000}
	require.NoError(t, model.DB.Create(&user).Error)
	for _, key := range []string{"empty", "restricted", "valid"} {
		token := model.Token{UserId: user.Id, Key: key, Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: key != "empty", ModelLimitsEnabled: key == "restricted", ModelLimits: "different-model"}
		require.NoError(t, model.DB.Create(&token).Error)
	}
	engine := gin.New()
	engine.Use(middleware.RequestId(), middleware.ErrorHeaders())
	SetRelayRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	for _, path := range []string{"/v1/images/generations", "/v1/images/edits", "/v1/videos"} {
		for _, tc := range []struct {
			key    string
			status int
			code   string
		}{
			{"", 401, "invalid_api_key"}, {"unknown", 401, "invalid_api_key"}, {"empty", 403, "token_quota_exhausted"},
			{"restricted", 403, "access_denied"}, {"valid", 503, "model_not_found"},
		} {
			t.Run(path+"/"+tc.code+tc.key, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"unavailable-media-model","prompt":"fixture"}`))
				req.Header.Set("Content-Type", "application/json")
				if tc.key != "" {
					req.Header.Set("Authorization", "Bearer sk-"+tc.key)
				}
				w := httptest.NewRecorder()
				engine.ServeHTTP(w, req)
				require.Equal(t, tc.status, w.Code, w.Body.String())
				assert.Equal(t, "relay", w.Header().Get("X-Relay-Error-Source"))
				assert.Equal(t, tc.code, w.Header().Get("X-Relay-Error-Code"))
				assert.NotEmpty(t, w.Header().Get(common.RequestIdKey))
				var result struct {
					Error struct{ Code, Type, Message string } `json:"error"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
				assert.Equal(t, "new_api_error", result.Error.Type)
				assert.Equal(t, tc.code, result.Error.Code)
				assert.NotEmpty(t, result.Error.Message)
				assert.NotContains(t, result.Error.Message, "sk-"+tc.key)
			})
		}
	}
}

func TestRelayProtocolAuthErrorHeaders(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	engine := gin.New()
	engine.Use(middleware.RequestId(), middleware.ErrorHeaders())
	SetDashboardRouter(engine)
	SetRelayRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	SetVideoRouter(engine)
	SetTaskRouter(engine)
	for _, endpoint := range []string{
		"GET /v1/models", "GET /v1beta/models", "GET /v1/responses", "GET /v1/realtime",
		"GET /v1/videos/task", "GET /v1/videos/task/content", "GET /v1/tasks/task",
		"GET /v1/tasks/task/artifacts", "GET /v1/dashboard/billing/usage",
		"POST /v1/messages", "POST /v1/chat/completions", "POST /v1/responses", "POST /v1/embeddings",
		"POST /v1/rerank", "POST /v1/audio/speech", "POST /v1/search", "POST /v1/fetch",
		"POST /v1/tasks/plugin", "POST /v1beta/models/test:generateContent",
	} {
		t.Run(endpoint, func(t *testing.T) {
			method, path, _ := strings.Cut(endpoint, " ")
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("X-Relay-Error-Source", "upstream")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			require.Equal(t, 401, w.Code, w.Body.String())
			assert.Equal(t, "relay", w.Header().Get("X-Relay-Error-Source"))
			assert.Equal(t, "invalid_api_key", w.Header().Get("X-Relay-Error-Code"))
			assert.NotEmpty(t, w.Header().Get(common.RequestIdKey))
		})
	}
}

func TestRelayFallbackHeadersAndRecovery(t *testing.T) {
	engine := gin.New()
	engine.Use(middleware.ErrorHeaders(), middleware.RelayPanicRecover())
	engine.GET("/denied", func(c *gin.Context) { c.AbortWithStatus(403) })
	engine.GET("/recover", func(c *gin.Context) { panic("sensitive panic") })
	engine.GET("/late", func(c *gin.Context) { c.String(200, "partial"); panic("sensitive panic") })
	engine.GET("/success", func(c *gin.Context) { c.Status(404); c.String(200, "ok") })
	for _, tc := range []struct {
		path   string
		status int
		code   string
	}{
		{"/denied", 403, "access_denied"}, {"/missing", 404, "not_found"}, {"/recover", 500, "server_error"}, {"/late", 200, ""}, {"/success", 200, ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			result := w.Result()
			defer result.Body.Close()
			assert.Equal(t, tc.status, result.StatusCode)
			assert.Equal(t, tc.code, result.Header.Get("X-Relay-Error-Code"))
			assert.NotContains(t, w.Body.String(), "sensitive panic")
			if tc.status == 200 {
				assert.Empty(t, result.Header.Get("X-Relay-Error-Source"))
			} else {
				assert.Equal(t, "relay", result.Header.Get("X-Relay-Error-Source"))
			}
			if tc.path == "/late" {
				assert.Equal(t, "partial", w.Body.String())
			}
		})
	}
}

func TestSeedAudio15NativeRelay(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}))
	service.InitHttpClient()
	const name = "doubao-seed-audio-1-5-261128"
	const path = "/doubao/api/v3/contents/generations"
	plugin, ok := jsplugin.DefaultRegistry.Get("seed-audio")
	require.True(t, ok)
	engine, registry := newPluginRouterTest(t, []*jsplugin.LoadedPlugin{plugin}, productionPluginRouteHandlers)
	engine.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch)
	user := model.User{Username: "ark-audio", Group: "default", Status: common.UserStatusEnabled, Quota: 30_000_000}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "audioclient", UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, model.DB.Create(&token).Error)

	var calls atomic.Int32
	type exchange struct{ request, response string }
	var current atomic.Pointer[exchange]
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v3/contents/generations", r.URL.Path)
		assert.Equal(t, "Bearer ark-channel", r.Header.Get("Authorization"))
		assert.Empty(t, r.Header.Get("X-Api-Key"))
		data, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		test := current.Load()
		assert.JSONEq(t, test.request, string(data))
		if test.response == "" {
			panic(http.ErrAbortHandler) // Disconnect after accepting the body.
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, test.response)
	}))
	t.Cleanup(upstream.Close)
	ch := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "ark-audio", Key: "ark-channel",
		BaseURL: &upstream.URL, Group: "default", Models: name}
	ch.SetSetting(dto.ChannelSettings{TaskPluginKey: "seed-audio"})
	require.NoError(t, ch.Insert())
	request := func(key, body, response string) *httptest.ResponseRecorder {
		current.Store(&exchange{body, response})
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer sk-"+key)
		}
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		return out
	}
	plain := fmt.Sprintf(`{"model":%q,"content":[{"type":"text","text":"wind"}]}`, name)
	require.Equal(t, http.StatusUnauthorized, request("", plain, "").Code)
	require.Equal(t, http.StatusBadRequest, request(token.Key, `{"model":"seed-audio-1.0","text_prompt":"wind"}`, "").Code)
	require.Equal(t, http.StatusBadRequest, request(token.Key, fmt.Sprintf(`{"model":%q,"content":[]}`, name), "").Code)
	assert.Zero(t, calls.Load())

	const text = `{"type":"text","text":"@音频1 海边","future_text":false}`
	const voice = `{"type":"audio_url","role":"reference_audio","audio_url":{"url":"data:audio/wav;base64,YWJj"}}`
	const video = `{"type":"video_url","role":"reference_video","video_url":{"url":"https://media.example/v.mp4?a=1&b=2"}}`
	const audio = `"audios":[{"url":"https://media.example/out.wav"}]`
	for _, tc := range []struct {
		name, content, options, result string
		ms                             int
		rate                           float64
	}{
		{"text", text, "", audio, 7501, 1},
		{"voice", voice + "," + text, `,"audio_config":{"pitch_rate":0,"new_option":true}`, audio, 3400, 1},
		{"image", text + `,{"type":"image_url","role":"reference_image","image_url":{"url":"https://media.example/a.jpg"}}`, "", audio, 5000, 1},
		{"video", voice + "," + text + "," + video, `,"include":["video_url"]`, audio + `,"video_url":"https://media.example/v.mp4"`, 64000, 6},
		{"dub", `{"type":"video_url","role":"dubbing_video","video_url":{"url":"https://media.example/v.mp4"}}`,
			`,"dubbing_config":{"target_language":"en","custom_subtitle":{"url":"https://media.example/source.srt","format":"srt"}},"include":["subtitles.srt","subtitles_source.srt","video_url"]`,
			audio + `,"video_url":"https://media.example/dub.mp4","subtitles":[{"url":"https://media.example/en.srt"}],"subtitles_source":[{"url":"https://media.example/zh.srt"}]`, 360000, 4},
		{"separate", text + `,{"type":"audio_url","role":"separate_audio","audio_url":{"url":"https://media.example/source.wav"}}`, "",
			`"audios":[{"type":"speaker","url":"https://media.example/1.wav"},{"type":"composite","url":"https://media.example/2.wav","description":"风和海浪"}]`, 720000, 0.35},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requestBody := fmt.Sprintf(`{"model":%q,"content":[%s]%s,"future":{"keep":[0,false,null,{"a":"b"}]},"metadata":{"caller":"me"},"mode":"separate_audio","seconds":0}`, name, tc.content, tc.options)
			responseBody := fmt.Sprintf(`{"id":"ark-job","model":%q,"created":1796800000,"content":{%s},"usage":{"duration_ms":%d,"final_duration_ms":500},"new_field":false}`, name, tc.result, tc.ms)
			before := calls.Load()
			out := request(token.Key, requestBody, responseBody)
			require.Equal(t, http.StatusOK, out.Code, out.Body.String())
			assert.JSONEq(t, responseBody, out.Body.String())
			assert.Equal(t, before+1, calls.Load())
			var task model.Task
			require.NoError(t, model.DB.Last(&task).Error)
			assert.Equal(t, model.TaskStatusSuccess, string(task.Status))
			assert.Empty(t, task.Data)
			assert.Equal(t, common.QuotaRound(float64(tc.ms)/60000*tc.rate/7.3*common.QuotaPerUnit), task.Quota)
			reserveSeconds := 360.0
			if tc.name == "separate" {
				reserveSeconds *= 6
			}
			estimate := task.PrivateData.BillingContext.TieredSnapshot.EstimatedQuotaBeforeGroup
			assert.InDelta(t, reserveSeconds/60*tc.rate/7.3*common.QuotaPerUnit, estimate, 1e-6)
		})
	}

	previousRetries := common.RetryTimes
	common.RetryTimes = 2
	t.Cleanup(func() { common.RetryTimes = previousRetries })
	var paid model.User
	require.NoError(t, model.DB.First(&paid, user.Id).Error)
	for _, tc := range []struct{ name, response string }{
		{"disconnect", ""},
		{"no tracks", `{"content":{"audios":[]},"usage":{"duration_ms":1000}}`},
		{"missing usage", `{"content":{` + audio + `}}`},
		{"invalid duration", `{"content":{` + audio + `},"usage":{"duration_ms":360001}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			out := request(token.Key, plain, tc.response)
			assert.GreaterOrEqual(t, out.Code, http.StatusInternalServerError)
			assert.NotContains(t, out.Body.String(), "ark-channel")
			assert.Equal(t, before+1, calls.Load(), "avoid duplicate generation on ambiguous failures")
			// Refunds also enqueue a cache update after the wallet balance changes.
			require.Eventually(t, func() bool { return gopool.WorkerCount() == 0 }, time.Second, time.Millisecond)
			var updated model.User
			require.NoError(t, model.DB.First(&updated, user.Id).Error)
			assert.Equal(t, paid.Quota, updated.Quota, "refund the full reservation")
		})
	}
}

type speakerTransport func(*http.Request) (*http.Response, error)

func (f speakerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The in-memory limiter retains counters across repeated runs of this test.
var speakerTestUsers atomic.Int64

func TestDoubaoSpeakers(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	user := model.User{
		Id: 7300000 + int(speakerTestUsers.Add(1)), Username: "speaker-user",
		Group: "default", Status: common.UserStatusEnabled, Quota: 100,
	}
	require.NoError(t, model.DB.Create(&user).Error)
	tokens := []model.Token{
		{UserId: user.Id, Key: "speakerkey", RemainQuota: 20, ModelLimitsEnabled: true, ModelLimits: "seed-tts-2.0"},
		{UserId: user.Id, Key: "v3key", RemainQuota: 20, ModelLimitsEnabled: true, ModelLimits: "doubao-seed-tts-3.0"},
		{UserId: user.Id, Key: "restricted", RemainQuota: 20, ModelLimitsEnabled: true, ModelLimits: "seed-audio-1.0"},
		{UserId: user.Id, Key: "expired", RemainQuota: 20, ExpiredTime: 1},
		{UserId: user.Id, Key: "disabled", RemainQuota: 20, Status: common.TokenStatusDisabled},
		{UserId: user.Id, Key: "empty"},
	}
	require.NoError(t, model.DB.Create(&tokens).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	channel := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "speaker-test", Status: common.ChannelStatusEnabled, Key: "unused"}
	require.NoError(t, model.DB.Create(&channel).Error)
	ability := model.Ability{Group: "default", Model: "seed-tts-2.0", ChannelId: channel.Id, Enabled: true}
	require.NoError(t, model.DB.Create(&ability).Error)

	const path = "/doubao/api/v3/tts/speakers"
	const list = `{"model":"seed-tts-2.0"}`
	request := func(engine *gin.Engine, key, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer sk-"+key)
		}
		resp := httptest.NewRecorder()
		engine.ServeHTTP(resp, req)
		require.Equal(t, status, resp.Code, resp.Body.String())
		if status == http.StatusBadGateway || status == http.StatusGatewayTimeout {
			assert.Equal(t, "upstream", resp.Header().Get(common.RelayErrorSourceHeader))
		}
		return resp.Body.String()
	}
	t.Setenv("VOLCENGINE_SPEECH_ACCESS_KEY_ID", "")
	t.Setenv("VOLCENGINE_SPEECH_SECRET_ACCESS_KEY", "")
	unconfigured := gin.New()
	SetRelayRouter(unconfigured)
	assert.Contains(t, request(unconfigured, "speakerkey", list, 503), "speakers_not_configured")

	t.Setenv("VOLCENGINE_SPEECH_ACCESS_KEY_ID", "exampleAK")
	t.Setenv("VOLCENGINE_SPEECH_SECRET_ACCESS_KEY", "exampleSK")
	engine := gin.New()
	SetRelayRouter(engine)
	const page1 = `{"Result":{"Total":4,"Speakers":[
		{"Status":"online","VoiceType":"zh_female_vv_uranus_bigtts","ResourceID":"seed-tts-2.0","Name":"Vivi","Gender":"女","Languages":[{"Language":"zh-cn"}]},
		{"Status":"offline","VoiceType":"offline","ResourceID":"seed-tts-2.0"},
		{"Status":"online","VoiceType":"old","ResourceID":"seed-tts-1.0","Name":"Old"}]}}`
	const page2 = `{"Result":{"Total":4,"Speakers":[
		{"Status":"online","VoiceType":"ad-Voice","ResourceID":"seed-tts-2.0","Name":"广告解说","Gender":"男","Age":"青年","Description":"旁白",
		"Languages":[{"Language":"zh-CN","Text":"sample"}],"Emotions":[{"Label":"开心","Value":"happy"}],
		"Categories":[{"Categories":["视频","口播"]}],"NormalLabels":["热门"],"SpecialLabels":["剪映同款"],"TrialURL":"https://example.org/sample.mp3"}]}}`
	pages := []int{}
	secondPage := `{"ResponseMetadata":{"Error":{"Code":"InvalidCredential","Message":"private diagnostic"}}}`
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = speakerTransport(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "https://open.volcengineapi.com/?Action=ListSpeakers&Version=2025-05-20", r.URL.String())
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Empty(t, r.Header.Get("X-Api-Key"))
		assert.Regexp(t, `^HMAC-SHA256 Credential=exampleAK/[0-9]{8}/cn-beijing/speech_saas_prod/request, SignedHeaders=content-type;host;x-content-sha256;x-date, Signature=[a-f0-9]{64}$`, r.Header.Get("Authorization"))
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("%x", sha256.Sum256(raw)), r.Header.Get("X-Content-Sha256"))
		var input struct{ Page int }
		assert.NoError(t, common.Unmarshal(raw, &input))
		assert.JSONEq(t, fmt.Sprintf(`{"ResourceIDs":["seed-tts-2.0"],"Page":%d,"Limit":100}`, input.Page), string(raw))
		pages = append(pages, input.Page)
		payload := page1
		if input.Page == 2 {
			payload = secondPage
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})

	for _, bad := range []string{
		`{}`, `{"model":"seed-tts-1.0"}`, `{"model":"seed-tts-2.0","limit":101}`,
		`{"model":"seed-tts-2.0","page":0}`, `{"model":"seed-tts-2.0","gender":"invalid"}`, list + list,
	} {
		request(engine, "speakerkey", bad, 400)
	}
	request(engine, "speakerkey", strings.Repeat(" ", 8193), 413)
	request(engine, "restricted", list, 403)
	assert.Empty(t, pages)
	failure := request(engine, "speakerkey", list, 502)
	assert.Contains(t, failure, "speakers_upstream_failed")
	assert.NotContains(t, failure, "private diagnostic")

	request(engine, "speakerkey", list, 502)
	assert.Equal(t, []int{1, 2}, pages, "failed refresh must back off")
	for _, broken := range []string{
		strings.Replace(page2, `"Total":4`, `"Total":5`, 1),
		strings.Replace(page2, "ad-Voice", "zh_female_vv_uranus_bigtts", 1),
	} {
		secondPage = broken
		restarted := gin.New()
		SetRelayRouter(restarted)
		request(restarted, "speakerkey", list, 502)
	}
	pages = nil
	secondPage = page2
	engine = gin.New()
	SetRelayRouter(engine)
	body := request(engine, "speakerkey", `{"model":"seed-tts-2.0","gender":"male","keyword":"口播","language":"zh-CN"}`, 200)
	assert.JSONEq(t, `{"model":"seed-tts-2.0","total":1,"page":1,"limit":20,"speakers":[{
		"voice":"ad-Voice","name":"广告解说","gender":"male","age":"青年","description":"旁白",
		"categories":["视频","口播"],"tags":["热门","剪映同款"],"languages":["zh-cn"],"emotions":["happy"],
		"trial_url":"https://example.org/sample.mp3"}]}`, body)
	for _, keyword := range []string{"广告", "AD-voice", "旁白", "剪映同款"} {
		reply := request(engine, "speakerkey", fmt.Sprintf(`{"model":"seed-tts-2.0","keyword":%q}`, keyword), 200)
		assert.Contains(t, reply, `"voice":"ad-Voice"`)
		assert.NotContains(t, reply, "Vivi")
	}
	second := request(engine, "speakerkey", `{"model":"seed-tts-2.0","page":2,"limit":1}`, 200)
	assert.Contains(t, second, `"total":2`)
	assert.Contains(t, second, `"voice":"ad-Voice"`)
	assert.NotContains(t, second, "Vivi")
	assert.Contains(t, request(engine, "speakerkey", `{"model":"seed-tts-2.0","language":"ja"}`, 200), `"speakers":[]`)

	for key, status := range map[string]int{"": 401, "unknown": 401, "restricted": 403, "empty": 403, "disabled": 401, "expired": 401} {
		request(engine, key, list, status)
	}
	const listV3 = `{"model":"doubao-seed-tts-3.0","language":"zh"}`
	request(engine, "v3key", listV3, 403)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: service.SeedTTS3Model, ChannelId: channel.Id, Enabled: true}).Error)
	v3Calls := 0
	http.DefaultTransport = speakerTransport(func(r *http.Request) (*http.Response, error) {
		v3Calls++
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.JSONEq(t, `{"ResourceIDs":["seed-tts-3.0"],"Page":1,"Limit":100}`, string(raw))
		const payload = `{"Result":{"Total":2,"Speakers":[
			{"Status":"online","ResourceID":"seed-tts-3.0","VoiceType":"ICL_uranus_female_guanhuaifuwu_女93_tob_v3","Languages":[{"Language":"zh"}]},
			{"Status":"online","ResourceID":"seed-tts-2.0","VoiceType":"v2","Languages":[{"Language":"zh"}]}]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	v3 := request(engine, "v3key", listV3, 200)
	assert.Contains(t, v3, `"model":"doubao-seed-tts-3.0"`)
	assert.Contains(t, v3, `"voice":"ICL_uranus_female_guanhuaifuwu_女93_tob_v3"`)
	assert.Contains(t, v3, `"total":1`)
	request(engine, "speakerkey", listV3, 403)
	request(engine, "v3key", list, 403)
	assert.Contains(t, request(engine, "speakerkey", list, 200), "Vivi")
	assert.Equal(t, v3, request(engine, "v3key", listV3, 200))
	assert.Equal(t, 1, v3Calls)

	t.Run("model rate limit applies on cache hits", func(t *testing.T) {
		enabled, minutes, groups := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes, setting.ModelRequestRateLimitGroup
		t.Cleanup(func() {
			setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = enabled, minutes
			setting.ModelRequestRateLimitGroup = groups
		})
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
		setting.ModelRequestRateLimitGroup = map[string][2]int{"default": {1, 0}}
		request(engine, "speakerkey", list, http.StatusOK)
		request(engine, "speakerkey", list, http.StatusTooManyRequests)
	})

	http.DefaultTransport = speakerTransport(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	timeout := gin.New()
	SetRelayRouter(timeout)
	assert.Contains(t, request(timeout, "speakerkey", list, 504), "speakers_timeout")
	require.NoError(t, model.DB.Model(&channel).Update("status", common.ChannelStatusManuallyDisabled).Error)
	request(engine, "speakerkey", list, 403)
	require.NoError(t, model.DB.Model(&channel).Update("status", common.ChannelStatusEnabled).Error)
	require.NoError(t, model.DB.Model(&ability).Update("enabled", false).Error)
	request(engine, "speakerkey", list, 403)
	assert.Equal(t, []int{1, 2}, pages)
	var after model.Token
	require.NoError(t, model.DB.First(&after, tokens[0].Id).Error)
	assert.Equal(t, 20, after.RemainQuota)
	assert.Zero(t, after.UsedQuota)
	require.NoError(t, model.DB.First(&user, user.Id).Error)
	assert.Equal(t, 100, user.Quota)

	// Only the model lookup should fail. Token authentication still succeeds.
	require.NoError(t, model.DB.Migrator().DropTable(&model.Channel{}))
	failedLookup := request(engine, "speakerkey", list, http.StatusInternalServerError)
	assert.Contains(t, failedLookup, "database_error")
	assert.NotContains(t, failedLookup, "ad-Voice")
}

func TestSpeakerCatalogExpiry(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		http.DefaultTransport = speakerTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 2 {
				return nil, context.DeadlineExceeded
			}
			if calls == 1 {
				// Fixed clock and test credentials, cross-checked with Volcengine Python SDK 1.0.231.
				assert.Equal(t, "HMAC-SHA256 Credential=ak/20000101/cn-beijing/speech_saas_prod/request, "+
					"SignedHeaders=content-type;host;x-content-sha256;x-date, "+
					"Signature=c96c5634269e328dafd6db7e37e24067524efe81ebb01ba6973c7dee5124f90c", r.Header.Get("Authorization"))
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Result":{"Total":0,"Speakers":[]}}`))}, nil
		})
		catalog := service.NewSpeakerCatalog("ak", "sk", service.SeedTTSModel)
		_, err := catalog.List(t.Context())
		require.NoError(t, err)
		time.Sleep(59 * time.Minute)
		_, err = catalog.List(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 1, calls)
		time.Sleep(time.Minute)
		_, err = catalog.List(t.Context())
		require.ErrorIs(t, err, context.DeadlineExceeded)
		time.Sleep(14 * time.Second)
		_, err = catalog.List(t.Context())
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, 2, calls)
		time.Sleep(time.Second)
		_, err = catalog.List(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 3, calls)
	})
}
