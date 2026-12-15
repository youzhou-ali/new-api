package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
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
