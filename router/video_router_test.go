package router

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetOpenAIVideoRouteRendersJimengTask(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previousDB := model.DB
	previousDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousSQLitePath := common.SQLitePath
	previousMasterNode := common.IsMasterNode
	previousRedisEnabled := common.RedisEnabled
	common.SQLitePath = t.TempDir() + "/router-video.db"
	common.IsMasterNode = false
	common.RedisEnabled = false
	t.Setenv("SQL_DSN", "")
	require.NoError(t, model.InitDB())
	database := model.DB
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Task{}))
	t.Cleanup(func() {
		sqlDB, closeErr := database.DB()
		require.NoError(t, closeErr)
		require.NoError(t, sqlDB.Close())
		model.DB = previousDB
		common.SetDatabaseTypes(previousDatabaseType, previousLogDatabaseType)
		common.SQLitePath = previousSQLitePath
		common.IsMasterNode = previousMasterNode
		common.RedisEnabled = previousRedisEnabled
	})

	require.NoError(t, database.Create(&model.User{
		Id:          91,
		Username:    "jimeng-fetch-user",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       100,
		Group:       "default",
		AuthVersion: 1,
	}).Error)
	require.NoError(t, database.Create(&model.Token{
		Id:             1,
		UserId:         91,
		Key:            "jimengfetch",
		Status:         common.TokenStatusEnabled,
		Name:           "jimeng fetch",
		ExpiredTime:    -1,
		UnlimitedQuota: true,
	}).Error)
	require.NoError(t, database.Create(&model.Channel{
		Id:     17,
		Type:   constant.ChannelTypeJimeng,
		Key:    "unused",
		Status: common.ChannelStatusEnabled,
		Name:   "jimeng fetch",
		Models: "jimeng_vgfm_t2v_l20",
		Group:  "default",
	}).Error)

	task := &model.Task{
		CreatedAt: 1710000000,
		UpdatedAt: 1710000060,
		TaskID:    "task_jimeng_public",
		Platform:  constant.TaskPlatform("jimeng"),
		UserId:    91,
		Group:     "default",
		ChannelId: 17,
		Status:    model.TaskStatusSuccess,
		Progress:  "100%",
		PrivateData: model.TaskPrivateData{
			ResultURL: "data:video/mp4;base64,ZGF0YQ==",
		},
	}
	task.SetData(map[string]any{
		"code": 10000,
		"data": map[string]any{
			"status":    "done",
			"task_id":   "jimeng-private-1",
			"video_url": "https://cdn.example/video.mp4",
		},
		"message": "success",
	})
	require.NoError(t, database.Create(task).Error)

	engine := gin.New()
	SetVideoRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	request := httptest.NewRequest(http.MethodGet, "/v1/videos/task_jimeng_public", nil)
	request.Header.Set("Authorization", "Bearer sk-jimengfetch")
	recorder := httptest.NewRecorder()

	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response struct {
		ID          string `json:"id"`
		Object      string `json:"object"`
		Status      string `json:"status"`
		Progress    int    `json:"progress"`
		CreatedAt   int64  `json:"created_at"`
		CompletedAt int64  `json:"completed_at"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, "task_jimeng_public", response.ID)
	assert.Equal(t, "video", response.Object)
	assert.Equal(t, "completed", response.Status)
	assert.Equal(t, 100, response.Progress)
	assert.Equal(t, int64(1710000000), response.CreatedAt)
	assert.Equal(t, int64(1710000060), response.CompletedAt)
	assert.NotContains(t, recorder.Body.String(), "cdn.example")
	assert.NotContains(t, recorder.Body.String(), "jimeng-private-1")

	for _, testCase := range []struct {
		name          string
		authorization string
		query         string
		wantStatus    int
	}{
		{name: "missing credential rejected", wantStatus: http.StatusUnauthorized},
		{name: "access rejected", query: "?access=not-a-video-credential", wantStatus: http.StatusUnauthorized},
		{name: "bearer accepted", authorization: "Bearer sk-jimengfetch", wantStatus: http.StatusOK},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest(
				http.MethodGet,
				"/v1/videos/task_jimeng_public/content"+testCase.query,
				nil,
			)
			if testCase.authorization != "" {
				request.Header.Set("Authorization", testCase.authorization)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, request)
			assert.Equal(t, testCase.wantStatus, recorder.Code, recorder.Body.String())
			if testCase.wantStatus == http.StatusOK {
				assert.Equal(t, "data", recorder.Body.String())
			}
		})
	}
}

// Exercise the Cube multipart request, async settlement, public response
// and authenticated download without contacting either Bailian or its CDN.
func TestBailianVideoRelay(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}))
	service.InitHttpClient()
	plugin, ok := jsplugin.DefaultRegistry.Get("alibaba")
	require.True(t, ok)
	engine, registry := newPluginRouterTest(t, []*jsplugin.LoadedPlugin{plugin}, productionPluginRouteHandlers)
	SetTaskPluginProtocolRouter(engine)
	SetTaskRouter(engine)
	engine.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch)
	user := model.User{Username: "bailian", Group: "default", Status: common.UserStatusEnabled, Quota: 30_000_000}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "videoclient", UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, model.DB.Create(&token).Error)
	base := "https://workspace.cn-beijing.maas.aliyuncs.com"
	ch := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "bailian", Key: "workspace-key",
		BaseURL: &base, Group: "default", Models: "happywan,wan2.2-animate-mix"}
	ch.SetSetting(dto.ChannelSettings{TaskPluginKey: "alibaba"})
	require.NoError(t, ch.Insert())
	previous, limit := service.GetTaskAdaptorFunc, constant.TaskQueryLimit
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(platform) }
	constant.TaskQueryLimit = 10
	t.Cleanup(func() {
		service.GetTaskAdaptorFunc, constant.TaskQueryLimit = previous, limit
	})

	const happyPath = "/api/v1/services/aigc/video-generation/video-synthesis"
	const mixPath = "/api/v1/services/aigc/image2video/video-synthesis"
	upstream := happyPath
	var expected, result string
	const cdn = "https://93.184.216.34/video.mp4"
	const frameURL = "https://93.184.216.34/frame.jpg?signature=private"
	transport := speakerTransport(func(r *http.Request) (*http.Response, error) {
		mime, payload := "application/json", ""
		switch r.URL.String() {
		case base + upstream:
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "Bearer workspace-key", r.Header.Get("Authorization"))
			assert.Equal(t, "enable", r.Header.Get("X-DashScope-Async"))
			if strings.Contains(expected, "oss://") {
				assert.Equal(t, "enable", r.Header.Get("X-DashScope-OssResourceResolve"))
			} else {
				assert.Empty(t, r.Header.Get("X-DashScope-OssResourceResolve"))
			}
			raw, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, expected, string(raw))
			payload = `{"output":{"task_status":"PENDING","task_id":"private-id"}}`
		case base + "/api/v1/tasks/private-id":
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "Bearer workspace-key", r.Header.Get("Authorization"))
			payload = result
		case frameURL:
			assert.Empty(t, r.Header.Get("Authorization"))
			mime, payload = "image/jpeg", "jpeg-bytes"
		case cdn:
			assert.Empty(t, r.Header.Get("Authorization"))
			mime, payload = "video/mp4", "mp4-bytes"
		default:
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {mime}}, Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
	})
	for _, client := range []*http.Client{service.GetHttpClient(), service.GetSSRFProtectedHTTPClient()} {
		original := client.Transport
		client.Transport = transport
		t.Cleanup(func() { client.Transport = original })
	}
	send := func(req *http.Request) string {
		req.Header.Set("Authorization", "Bearer sk-"+token.Key)
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		require.Equal(t, http.StatusOK, out.Code, out.Body.String())
		assert.NotContains(t, out.Body.String(), "private-id")
		if strings.HasPrefix(req.URL.Path, "/v1/videos") {
			assert.NotContains(t, out.Body.String(), cdn)
			assert.NotContains(t, out.Body.String(), frameURL)
		}
		return out.Body.String()
	}
	submit := func(req *http.Request) string {
		var created struct{ ID string }
		require.NoError(t, common.Unmarshal([]byte(send(req)), &created))
		require.NotEmpty(t, created.ID)
		return "/v1/videos/" + created.ID
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	for name, value := range map[string]string{
		"model": "happywan", "prompt": "sunrise", "size": "720p",
		"metadata_json": `{"duration":4,"return_last_frame":true,"generate_audio":false,"ratio":"9:16","content":[{"type":"image_url","role":"last_frame","image_url":{"url":"data:image/png;base64,Yg=="}}]}`,
	} {
		require.NoError(t, writer.WriteField(name, value))
	}
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="input_reference"; filename="input_reference.png"`}, "Content-Type": {"image/png"}})
	require.NoError(t, err)
	_, err = part.Write([]byte("a"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/v1/videos", &form)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	expected = `{"model":"happywan","input":{"prompt":"sunrise","media":[{"type":"first_frame","url":"data:image/png;base64,YQ=="},{"type":"last_frame","url":"data:image/png;base64,Yg=="}]},"parameters":{"ratio":"9:16","duration":4,"return_last_frame":true,"audio":false,"resolution":"720P"}}`
	path := submit(req)
	result = fmt.Sprintf(`{"output":{"task_id":"private-id","task_status":"SUCCEEDED","video_url":%q,"last_frame_url":%q},"usage":{"SR":720,"input_video_duration":0,"output_video_duration":3.5,"duration":3.5}}`, cdn, frameURL)
	service.RunTaskPollingOnce(t.Context(), nil)
	var video struct {
		Status, Seconds, Size string
		LastFrameURL          string `json:"last_frame_url"`
	}
	require.NoError(t, common.Unmarshal([]byte(send(httptest.NewRequest(http.MethodGet, path, nil))), &video))
	require.Equal(t, "completed", video.Status)
	assert.Equal(t, "3.5", video.Seconds)
	assert.Equal(t, "720p", video.Size)
	taskID := strings.TrimPrefix(path, "/v1/videos/")
	require.Equal(t, "/v1/tasks/"+taskID+"/artifacts/last_frame/content", video.LastFrameURL)
	assert.Equal(t, "jpeg-bytes", send(httptest.NewRequest(http.MethodGet, video.LastFrameURL, nil)))
	assert.JSONEq(t, strings.ReplaceAll(result, "private-id", taskID), send(httptest.NewRequest(http.MethodGet, "/ali/api/v1/tasks/"+taskID, nil)))
	assert.Equal(t, "mp4-bytes", send(httptest.NewRequest(http.MethodGet, path+"/content", nil)))
	balance := func() int {
		t.Helper()
		var current model.User
		require.NoError(t, model.DB.First(&current, user.Id).Error)
		return current.Quota
	}
	quota := func(cny float64) int { return common.QuotaRound(cny / 7 * common.QuotaPerUnit) }
	assert.Equal(t, quota(3.5*0.60), user.Quota-balance())

	for _, duration := range []int{45, -1} {
		before := balance()
		req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(fmt.Sprintf(`{"model":"happywan","prompt":"x","seconds":5,"duration":%d}`, duration)))
		req.Header.Set("Authorization", "Bearer sk-"+token.Key)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		assert.Equal(t, http.StatusBadRequest, out.Code, out.Body.String())
		assert.Equal(t, before, balance())
	}
	before := balance()
	expected = `{"model":"happywan","input":{"prompt":"x"},"parameters":{"duration":5,"resolution":"480P","ratio":"adaptive"}}`
	req = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"happywan","prompt":"x","metadata":{"duration":5,"resolution":"480P"}}`))
	req.Header.Set("Content-Type", "application/json")
	path = submit(req)
	assert.Equal(t, quota(5*0.30), before-balance())
	result = fmt.Sprintf(`{"output":{"task_id":"private-id","task_status":"SUCCEEDED","video_url":%q},"usage":{"SR":480,"duration":5}}`, cdn)
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.NotContains(t, send(httptest.NewRequest(http.MethodGet, path, nil)), "last_frame_url")
	assert.Equal(t, quota(5*0.30), before-balance())

	// The native endpoints retain the vendor JSON, including new options, false
	// flags, and omitted defaults. The gateway owns both the API key and task ID.
	createNative := func() string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/ali"+upstream, strings.NewReader(expected))
		req.Header.Set("Content-Type", "application/json")
		var created struct {
			Output struct {
				TaskID string `json:"task_id"`
			}
		}
		require.NoError(t, common.Unmarshal([]byte(send(req)), &created))
		require.NotEmpty(t, created.Output.TaskID)
		return created.Output.TaskID
	}
	before = balance()
	for endpoint, bad := range map[string]string{
		happyPath: `{"model":"happywan","input":{"prompt":"x"},"parameters":{"duration":46}}`,
		mixPath:   `{"model":"wan2.2-animate-mix","input":{"image_url":"https://cdn.example/a.png","video_url":"https://cdn.example/v.mp4"},"parameters":{"mode":"invalid"}}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/ali"+endpoint, strings.NewReader(bad))
		req.Header.Set("Authorization", "Bearer sk-"+token.Key)
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		assert.Equal(t, http.StatusBadRequest, out.Code, out.Body.String())
		assert.Equal(t, before, balance())
	}

	expected = `{"model":"happywan","input":{"prompt":"  edit  ","media":[{"type":"reference_video","url":"oss://dashscope-instant/clip.mp4"},{"type":"reference_image","url":"https://cdn.example/actor.png"}]},"parameters":{"reference_task_type":"edit","duration":-1,"resolution":"720P","audio":false,"future_option":{"seed":0}}}`
	id := createNative()
	assert.Equal(t, quota(90*0.60), before-balance())
	result = fmt.Sprintf(`{"output":{"task_id":"private-id","task_status":"SUCCEEDED","video_url":%q},"usage":{"SR":720,"input_video_duration":5,"output_video_duration":4.8,"duration":9.8}}`, cdn)
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.JSONEq(t, strings.ReplaceAll(result, "private-id", id), send(httptest.NewRequest(http.MethodGet, "/ali/api/v1/tasks/"+id, nil)))
	assert.Equal(t, quota(9.8*0.60), before-balance())
	var edit struct{ Seconds string }
	require.NoError(t, common.Unmarshal([]byte(send(httptest.NewRequest(http.MethodGet, "/v1/videos/"+id, nil))), &edit))
	assert.Equal(t, "4.8", edit.Seconds)

	before = balance()
	expected = `{"model":"happywan","input":{"prompt":"x","media":[{"type":"reference_video","url":"https://cdn.example/clip.mp4"}]}}`
	createNative()
	assert.Equal(t, quota(90*1.20), before-balance())
	result = fmt.Sprintf(`{"output":{"task_id":"private-id","task_status":"SUCCEEDED","video_url":%q},"usage":{"SR":1080,"input_video_duration":45.03,"output_video_duration":5,"duration":50.03}}`, cdn)
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.Equal(t, quota(50.03*1.20), before-balance())

	upstream = mixPath
	for _, mode := range []struct {
		request, reported string
		price             float64
	}{{"wan-std", "standard", 0.60}, {"wan-pro", "pro", 0.90}} {
		before = balance()
		expected = fmt.Sprintf(`{"model":"wan2.2-animate-mix","input":{"image_url":"https://cdn.example/actor.png","video_url":"https://cdn.example/clip.mp4","watermark":false},"parameters":{"mode":%q,"check_image":false,"future_option":0}}`, mode.request)
		id = createNative()
		assert.Equal(t, quota(30*mode.price), before-balance())
		result = fmt.Sprintf(`{"output":{"task_id":"private-id","task_status":"SUCCEEDED","results":{"video_url":%q}},"usage":{"video_duration":5.2,"video_ratio":%q}}`, cdn, mode.reported)
		service.RunTaskPollingOnce(t.Context(), nil)
		assert.JSONEq(t, strings.ReplaceAll(result, "private-id", id), send(httptest.NewRequest(http.MethodGet, "/ali/api/v1/tasks/"+id, nil)))
		assert.Equal(t, quota(5.2*mode.price), before-balance())
		assert.Equal(t, "mp4-bytes", send(httptest.NewRequest(http.MethodGet, "/v1/videos/"+id+"/content", nil)))
	}

	before = balance()
	req = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(expected))
	req.Header.Set("Content-Type", "application/json")
	path = submit(req)
	assert.Equal(t, quota(30*0.90), before-balance())
	result = `{"output":{"task_id":"private-id","task_status":"FAILED","code":"InvalidParameter","message":"invalid input"}}`
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.Contains(t, send(httptest.NewRequest(http.MethodGet, path, nil)), "failed")
	assert.Equal(t, before, balance())
}
func TestSandAIVideoRelay(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}))
	service.InitHttpClient()
	plugin, ok := jsplugin.DefaultRegistry.Get("sandai")
	require.True(t, ok)
	assert.Equal(t, []string{"magi-2"}, plugin.Meta.Models)
	assert.Empty(t, plugin.Meta.ChannelTypes)
	assert.Empty(t, plugin.Meta.Routes)
	engine, registry := newPluginRouterTest(t, []*jsplugin.LoadedPlugin{plugin}, productionPluginRouteHandlers)
	SetTaskPluginProtocolRouter(engine)
	SetTaskRouter(engine)
	engine.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch)

	user := model.User{Username: "sandai", Group: "default", Status: common.UserStatusEnabled, Quota: 30_000_000}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, model.DB.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "sandaivideoclient", UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, model.DB.Create(&token).Error)
	ch := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: "sandai", Key: "sand-key",
		BaseURL: &plugin.Meta.BaseURL, Group: "default", Models: "magi-2,video-alias",
		ModelMapping: common.GetPointer(`{"video-alias":"magi-2"}`)}
	ch.SetSetting(dto.ChannelSettings{TaskPluginKey: "sandai"})
	require.NoError(t, ch.Insert())
	// The alias cache outlives each test's in-memory database.
	model.InitChannelCache()
	t.Cleanup(func() {
		assert.NoError(t, ch.Delete())
		model.InitChannelCache()
	})
	previous, limit := service.GetTaskAdaptorFunc, constant.TaskQueryLimit
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(platform) }
	constant.TaskQueryLimit = 10
	t.Cleanup(func() {
		service.GetTaskAdaptorFunc, constant.TaskQueryLimit = previous, limit
	})

	const tasks = "https://api.sandai.cn/compatible/ark/api/v3/contents/generations/tasks"
	const privateID = "987654321012345678"
	const cdn = "https://93.184.216.34/video.mp4?signature=fresh"
	var expected, result string
	var submitted, queries int
	var disconnectNext bool
	submitStatus, submitBody := http.StatusOK, fmt.Sprintf(`{"id":%q}`, privateID)
	transport := speakerTransport(func(r *http.Request) (*http.Response, error) {
		status, mime, payload := http.StatusOK, "application/json", ""
		switch r.URL.String() {
		case tasks:
			submitted++
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "Bearer sand-key", r.Header.Get("Authorization"))
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, expected, string(body))
			if disconnectNext {
				disconnectNext = false
				return nil, io.ErrUnexpectedEOF
			}
			status, payload = submitStatus, submitBody
		case tasks + "/" + privateID:
			queries++
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "Bearer sand-key", r.Header.Get("Authorization"))
			payload = result
		case cdn:
			assert.Empty(t, r.Header.Get("Authorization"))
			mime, payload = "video/mp4", "mp4-bytes"
		default:
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {mime}}, Body: io.NopCloser(strings.NewReader(payload)), Request: r}, nil
	})
	for _, client := range []*http.Client{service.GetHttpClient(), service.GetSSRFProtectedHTTPClient()} {
		original := client.Transport
		client.Transport = transport
		t.Cleanup(func() { client.Transport = original })
	}

	send := func(req *http.Request, status int) string {
		t.Helper()
		req.Header.Set("Authorization", "Bearer sk-"+token.Key)
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		require.Equal(t, status, out.Code, out.Body.String())
		for _, private := range []string{privateID, "signature=", "sand-key"} {
			assert.NotContains(t, out.Body.String(), private)
		}
		return out.Body.String()
	}
	jsonRequest := func(body string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	submit := func(req *http.Request) string {
		t.Helper()
		var task struct{ ID string }
		require.NoError(t, common.Unmarshal([]byte(send(req, http.StatusOK)), &task))
		require.NotEmpty(t, task.ID)
		return "/v1/videos/" + task.ID
	}
	spent := func() int {
		t.Helper()
		var current model.User
		require.NoError(t, model.DB.First(&current, user.Id).Error)
		return user.Quota - current.Quota
	}
	cost := func(seconds float64) int { return common.QuotaRound(seconds * 0.50 / 7 * common.QuotaPerUnit) }
	for _, fields := range []string{
		`"seconds":3`, `"seconds":30.5`, `"metadata":{"duration":31}`, `"seconds":4,"metadata_json":"{\"duration\":30}"`,
		`"size":"720p"`, `"ratio":"2:1"`, `"metadata":{"callback_url":"https://example.com"}`,
		`"content":[{"type":"image_url","role":"last_frame","image_url":{"url":"https://example.com/end.jpg"}}]`,
		`"input_reference":"https://example.com/frame.jpg","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/ref.mp4"}}]`,
		`"content":[{"type":"image_url","role":"first_frame","image_url":{"url":{"__fileRef":"malformed"}}}]`,
	} {
		send(jsonRequest(`{"model":"magi-2","prompt":"x",`+fields+`}`), http.StatusBadRequest)
	}
	assert.Zero(t, submitted)
	assert.Zero(t, spent())

	// Cube sends the first frame as a file and the last frame in metadata_json.
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	for name, value := range map[string]string{
		"model": "magi-2", "prompt": "sunrise", "seconds": "-1", "size": "1080p",
		"metadata_json": `{"seed":0,"generate_audio":false,"ratio":"9:16","content":[{"type":"image_url","role":"last_frame","image_url":{"url":"data:image/png;base64,Yg=="}}]}`,
	} {
		require.NoError(t, writer.WriteField(name, value))
	}
	part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="input_reference"; filename="frame.png"`}, "Content-Type": {"image/png"}})
	require.NoError(t, err)
	_, err = part.Write([]byte("a"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/v1/videos", &form)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	expected = `{"model":"magi-2","duration":-1,"resolution":"1080p","ratio":"9:16","seed":0,"generate_audio":false,"content":[
		{"type":"text","text":"sunrise"},{"type":"image_url","role":"first_frame","image_url":{"url":"data:image/png;base64,YQ=="}},
		{"type":"image_url","role":"last_frame","image_url":{"url":"data:image/png;base64,Yg=="}}]}`
	path := submit(req)
	require.Equal(t, cost(30), spent())
	status := func() string {
		t.Helper()
		return send(httptest.NewRequest(http.MethodGet, path, nil), http.StatusOK)
	}
	for _, step := range []struct{ upstream, public string }{{"queued", "queued"}, {"running", "in_progress"}} {
		result = fmt.Sprintf(`{"id":%q,"status":%q}`, privateID, step.upstream)
		service.RunTaskPollingOnce(t.Context(), nil)
		assert.Contains(t, status(), `"status":"`+step.public+`"`)
		assert.Equal(t, cost(30), spent())
	}
	result = `{"status":"succeeded","duration":8,"updated_at":1,"content":{"video_url":"https://93.184.216.34/video.mp4?signature=expired"}}`
	service.RunTaskPollingOnce(t.Context(), nil)
	var video struct{ Status, Seconds, Size, Model string }
	require.NoError(t, common.Unmarshal([]byte(status()), &video))
	require.Equal(t, "completed", video.Status)
	assert.Equal(t, "magi-2", video.Model)
	assert.Equal(t, "8", video.Seconds)
	assert.Equal(t, "1080p", video.Size)
	assert.Equal(t, cost(8), spent())
	result = fmt.Sprintf(`{"status":"succeeded","duration":8,"content":{"video_url":%q}}`, cdn)
	assert.Equal(t, "mp4-bytes", send(httptest.NewRequest(http.MethodGet, path+"/content", nil), http.StatusOK))
	assert.Equal(t, 4, queries)
	assert.Equal(t, cost(8), spent())

	const refs = `[{"type":"image_url","role":"reference_image","image_url":{"url":"https://example.com/a.jpg"}},
		{"type":"video_url","role":"reference_video","video_url":{"url":"https://example.com/b.mp4"}},
		{"type":"audio_url","role":"reference_audio","audio_url":{"url":"data:audio/wav;base64,YQ=="}}]`
	expected = `{"model":"magi-2","duration":30,"ratio":"adaptive","resolution":"1080p","content":` + refs + `}`
	path = submit(jsonRequest(`{"model":"magi-2","seconds":30,"metadata":{"content":` + refs + `}}`))
	assert.Equal(t, cost(8)+cost(30), spent())
	result = `{"status":"failed","error":{"code":"InvalidParameter","message":"invalid reference"}}`
	service.RunTaskPollingOnce(t.Context(), nil)
	failed := status()
	assert.Contains(t, failed, `"status":"failed"`)
	assert.Contains(t, failed, "InvalidParameter")
	assert.Equal(t, cost(8), spent())

	expected = `{"model":"magi-2","duration":5,"ratio":"adaptive","resolution":"1080p","content":[{"type":"text","text":"waves"}]}`
	path = submit(jsonRequest(`{"model":"magi-2","prompt":"waves"}`))
	assert.Equal(t, cost(8)+cost(5), spent())
	result = fmt.Sprintf(`{"status":"succeeded","updated_at":%d,"content":{"video_url":%q}}`, time.Now().Unix(), cdn)
	service.RunTaskPollingOnce(t.Context(), nil)
	before := queries
	assert.Equal(t, "mp4-bytes", send(httptest.NewRequest(http.MethodGet, path+"/content", nil), http.StatusOK))
	assert.Equal(t, before, queries)
	assert.Equal(t, cost(8)+cost(5), spent())
	assert.Equal(t, 3, submitted)

	expected = `{"model":"magi-2","duration":4,"ratio":"16:9","resolution":"1080p","generate_audio":false,"content":[{"type":"text","text":"waves"}]}`
	const request = `{"model":"magi-2","prompt":"waves","duration":4,"ratio":"16:9","generate_audio":false}`
	previousRetries := common.RetryTimes
	common.RetryTimes = 2
	t.Cleanup(func() { common.RetryTimes = previousRetries })
	for _, tc := range []struct {
		name     string
		upstream int
		body     string
		status   int
		attempts int
	}{
		{"unavailable", http.StatusServiceUnavailable, `{"error":{"code":"ServiceUnavailable"}}`, http.StatusServiceUnavailable, 3},
		{"missing task ID", http.StatusOK, `{"id":""}`, http.StatusBadGateway, 3},
		{"gateway timeout", http.StatusGatewayTimeout, `{"error":{"code":"GatewayTimeout"}}`, http.StatusGatewayTimeout, 1},
		{"invalid key", http.StatusUnauthorized, `{"error":{"code":"AuthenticationError","message":"Invalid API key"}}`, http.StatusUnauthorized, 3},
		{"rate limited", http.StatusTooManyRequests, `{"error":{"code":"RateLimitExceeded"}}`, http.StatusTooManyRequests, 3},
	} {
		submitStatus, submitBody = tc.upstream, tc.body
		before := submitted
		send(jsonRequest(request), tc.status)
		assert.Equal(t, tc.attempts, submitted-before, tc.name)
		// Submission failures refund the wallet asynchronously.
		require.EventuallyWithT(t, func(check *assert.CollectT) {
			var current model.User
			if assert.NoError(check, model.DB.First(&current, user.Id).Error) {
				assert.Equal(check, cost(8)+cost(5), user.Quota-current.Quota, tc.name)
			}
		}, time.Second, time.Millisecond)
	}

	submitStatus, submitBody = http.StatusOK, fmt.Sprintf(`{"id":%q}`, privateID)
	// Losing the first reply should retry the mapped request and charge the wallet once.
	disconnectNext = true
	beforeSubmit := submitted
	path = submit(jsonRequest(strings.Replace(request, "magi-2", "video-alias", 1)))
	assert.Equal(t, 2, submitted-beforeSubmit)
	assert.Equal(t, cost(8)+cost(5)+cost(4), spent())
	result = fmt.Sprintf(`{"status":"succeeded","duration":4,"content":{"video_url":%q}}`, cdn)
	service.RunTaskPollingOnce(t.Context(), nil)
	aliasStatus := status()
	assert.Contains(t, aliasStatus, `"status":"completed"`)
	assert.Contains(t, aliasStatus, `"model":"video-alias"`)
	assert.Equal(t, cost(8)+cost(5)+cost(4), spent())
}

func TestPersonalSeedanceVideoRelay(t *testing.T) {
	setupRelayRouterTestDB(t)
	// This fixture restores the process Redis flag on cleanup. Keep async
	// performance samples out of the fixture while retaining billing logs.
	const metricsKey = "perf_metrics_setting.enabled"
	metrics := config.GlobalConfig.ExportAllConfigs()[metricsKey]
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{metricsKey: metrics}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{metricsKey: "false"}))
	require.NoError(t, i18n.Init())
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Task{}, &model.Log{}))
	service.InitHttpClient()
	engine := gin.New()
	engine.Use(middleware.UsageTags(), middleware.BodyStorageCleanup())
	SetTaskPluginProtocolRouter(engine)
	SetTaskRouter(engine)
	user := model.User{Username: "personal-seedance", Status: common.UserStatusEnabled, Group: "default", Quota: common.QuotaRound(20 * common.QuotaPerUnit)}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, model.DB.Create(&user).Error)
	usable, ratios := setting.UserUsableGroups2JSONString(), ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usable))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(ratios))
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Official","auto":"Auto","personal":"Personal"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"personal":1}`))
	// Even a sibling with identical group access cannot use the owner's CLI.
	for i, key := range []string{"owner", "sibling"} {
		token := model.Token{Id: 41 + i, UserId: user.Id, Key: key, RemainQuota: user.Quota, ExpiredTime: -1, Group: "auto"}
		require.NoError(t, token.SetAutoGroups([]string{"personal", "default"}))
		require.NoError(t, model.DB.Create(&token).Error)
	}
	const privateURL = "http://127.0.0.1:8197"
	const officialURL = "https://ark.example.com"
	const seed20 = "doubao-seedance-2-0-260128"
	const seed25 = "doubao-seedance-2-5-260628"
	seeds := []string{seed20, seed25, "doubao-seedance-2-0-fast-260128", "doubao-seedance-2-0-mini-260615",
		"doubao-seedance-2-5-flash-261115", "doubao-seedance-2-6-261215", "doubao-seedance-2-6-flash-261215"}
	personal := append(slices.Clone(seeds), "happywan")
	// The built-in personal plugin never inherits a model-level expression.
	// Its presence must not change which official prices an admin can save.
	for _, name := range seeds {
		assert.NoError(t, model.ValidateModelPricing(name, model.PricingValues{"billing_setting.billing_expr": `u("tokens")`}))
		assert.ErrorContains(t, model.ValidateModelPricing(name, model.PricingValues{"billing_setting.billing_expr": `u("unknown")`}), "not declared")
	}
	assert.NoError(t, model.ValidateModelPricing("happywan", model.PricingValues{"billing_setting.billing_expr": `u("resolution") == "720P" ? u("seconds") : 0`}))
	prevAddress := system_setting.TaskPublicAddress
	system_setting.TaskPublicAddress = "https://relay.example.com"
	t.Cleanup(func() { system_setting.TaskPublicAddress = prevAddress })
	t.Setenv("JIMENG_CLI_URL", privateURL)
	t.Setenv("JIMENG_CLI_SHARED", "false")
	t.Setenv("JIMENG_CLI_TOKEN_ID", "41")
	var jimengChannel model.Channel
	expectedLimit := "10"
	for _, channel := range []struct{ plugin, base, models, group string }{
		{service.JimengCLI, privateURL, strings.Join(personal, ","), "personal"},
		{"doubao", officialURL, strings.Join(seeds, ","), "default"},
		{"alibaba", "https://bailian.example.com", "happywan", "default"},
	} {
		c := model.Channel{Type: constant.ChannelTypeTaskPlugin, Name: channel.plugin, BaseURL: &channel.base, Group: channel.group,
			Models: channel.models, Status: common.ChannelStatusEnabled, Key: channel.plugin + "-secret"}
		c.SetSetting(dto.ChannelSettings{TaskPluginKey: channel.plugin})
		require.NoError(t, c.Insert())
		if channel.plugin == service.JimengCLI {
			jimengChannel = c
		}
	}
	model.InitChannelCache()
	original := billing_setting.GetPluginBillingExprCopy()
	pricing := func(m map[string]string) {
		t.Helper()
		raw, err := common.Marshal(m)
		require.NoError(t, err)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(raw)}))
	}
	variants := make(map[string]string)
	for _, name := range seeds {
		variants["doubao::"+name] = `tier("official", 0.01)`
	}
	variants["alibaba::happywan"] = `tier("bailian", 0.02)`
	prevHandler, prevAdaptor, limit := service.JimengOfficialHandler, service.GetTaskAdaptorFunc, constant.TaskQueryLimit
	prevTimeout := constant.TaskTimeoutMinutes
	constant.TaskTimeoutMinutes = 60
	service.JimengOfficialHandler = NewJimengOfficialHandler()
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(platform) }
	constant.TaskQueryLimit = 10
	t.Cleanup(func() {
		service.JimengOfficialHandler, service.GetTaskAdaptorFunc, constant.TaskQueryLimit = prevHandler, prevAdaptor, limit
		constant.TaskTimeoutMinutes = prevTimeout
		pricing(original)
		model.InitChannelCache()
	})
	var staged, claimed, official, polls int
	var originalBody, officialBody string
	fallback := false
	fallbackReason := "insufficient_credits"
	lostReceipt := true
	failOfficial := false
	transport := speakerTransport(func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		mime, body, code := "application/json", "", http.StatusOK
		switch req.URL.Host {
		case "127.0.0.1:8197":
			if path != "/ready" {
				assert.Equal(t, "Bearer jimeng-cli-secret", req.Header.Get("Authorization"))
			}
			parts := strings.Split(path, "/")
			switch {
			case path == "/ready":
				code = http.StatusNoContent
			case req.Method == "GET" && len(parts) == 3:
				body = fmt.Sprintf(`{"id":%q,"status":"staged"}`, parts[2])
			case strings.HasSuffix(path, "/poll"):
				assert.Equal(t, fmt.Sprint(jimengChannel.Id), req.Header.Get("X-Jimeng-Channel-ID"))
				assert.Equal(t, expectedLimit, req.Header.Get("X-Jimeng-Max-In-Flight"))
				polls++
				state := "succeeded"
				if fallback {
					state = "fallback"
				}
				body = fmt.Sprintf(`{"id":%q,"status":%q,"duration":6,"resolution":"1080p","reason":%q}`, parts[2], state, fallbackReason)
				if !fallback && strings.Contains(originalBody, `"return_last_frame":true`) {
					frameType := "image/png"
					if strings.Contains(originalBody, "happywan") {
						frameType = "image/jpeg"
					}
					body = strings.TrimSuffix(body, "}") + `,"last_frame_mime":"` + frameType + `"}`
				}
			case strings.HasSuffix(path, "/last_frame"):
				mime, body = "image/png", "personal-frame"
				if strings.Contains(originalBody, "happywan") {
					mime = "image/jpeg"
				}
			case strings.HasSuffix(path, "/claim"):
				claimed++
				body = originalBody
			case strings.HasSuffix(path, "/content"):
				mime, body = "video/mp4", "personal-video"
			default:
				staged++
				data, err := io.ReadAll(req.Body)
				assert.NoError(t, err)
				originalBody = string(data)
				if lostReceipt {
					lostReceipt = false
					return nil, io.ErrUnexpectedEOF
				}
				body = fmt.Sprintf(`{"id":%q,"status":"staged"}`, parts[2])
			}
		case "ark.example.com":
			assert.Equal(t, "Bearer doubao-secret", req.Header.Get("Authorization"))
			if req.Method == "POST" {
				official++
				data, err := io.ReadAll(req.Body)
				assert.NoError(t, err)
				officialBody = string(data)
				body = fmt.Sprintf(`{"id":"vendor-%d"}`, official)
			} else if failOfficial {
				body = `{"status":"failed","error":{"code":"ServiceError","message":"technical failure"}}`
			} else {
				body = `{"status":"succeeded","duration":6,"resolution":"1080p","content":{"video_url":"https://93.184.216.34/official.mp4"}}`
				if strings.Contains(officialBody, `"return_last_frame":true`) {
					body = strings.TrimSuffix(body, "}}") + `,"last_frame_url":"https://93.184.216.34/end.png"}}`
				}
			}
		case "bailian.example.com":
			assert.Equal(t, "Bearer alibaba-secret", req.Header.Get("Authorization"))
			if req.Method == "POST" {
				assert.Equal(t, "/api/v1/services/aigc/video-generation/video-synthesis", path)
				official++
				data, err := io.ReadAll(req.Body)
				assert.NoError(t, err)
				officialBody = string(data)
				body = fmt.Sprintf(`{"output":{"task_status":"PENDING","task_id":"wan-%d"}}`, official)
			} else {
				body = `{"output":{"task_status":"SUCCEEDED","video_url":"https://93.184.216.34/official.mp4"},"usage":{"SR":720,"output_video_duration":5.5,"input_video_duration":4,"duration":9.5}}`
				if strings.Contains(officialBody, `"return_last_frame":true`) {
					body = strings.Replace(body, `"video_url":`, `"last_frame_url":"https://93.184.216.34/end.jpg","video_url":`, 1)
				}
			}
		case "93.184.216.34":
			assert.Empty(t, req.Header.Get("Authorization"))
			mime, body = "video/mp4", "official-video"
			if path == "/end.png" {
				mime, body = "image/png", "official-frame"
			} else if path == "/end.jpg" {
				mime, body = "image/jpeg", "official-frame"
			}
		default:
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {mime}}, Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, client := range []*http.Client{service.GetHttpClient(), service.GetSSRFProtectedHTTPClient(), service.JimengClient} {
		prev := client.Transport
		client.Transport = transport
		t.Cleanup(func() { client.Transport = prev })
	}
	send := func(key, path, body string, status int) string {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer sk-"+key)
		req.Header.Set(common.UsageRefKey, "seedance-check")
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		require.Equal(t, status, out.Code, out.Body.String())
		assert.NotContains(t, out.Body.String(), "secret")
		return out.Body.String()
	}
	submit := func(key, body string) string {
		t.Helper()
		var video struct{ ID string }
		require.NoError(t, common.Unmarshal([]byte(send(key, "/v1/videos", body, 200)), &video))
		require.NotEmpty(t, video.ID)
		return video.ID
	}
	const text = `{"model":"doubao-seedance-2-0-260128","prompt":"water","seconds":6,"size":"1080p","metadata":{"ratio":"9:16"}}`
	const silent = `{"model":"doubao-seedance-2-0-260128","prompt":"water","seconds":6,"size":"1080p","metadata":{"ratio":"9:16","generate_audio":false}}`
	pricing(variants)
	send("owner", "/v1/videos", text, 400)
	assert.Zero(t, staged)
	for _, name := range personal {
		variants["jimeng-cli::"+name] = `tier("jimeng_free", 0)`
	}
	pricing(variants)
	checkFrame := func(id string, wan bool, source string) {
		t.Helper()
		path := "/v1/tasks/" + id + "/artifacts"
		frame := path + "/last_frame/content"
		output := send("owner", "/v1/videos/"+id, "", 200)
		listing := send("owner", path, "", 200)
		require.Contains(t, listing, frame)
		assert.NotContains(t, listing, "?access=")
		assert.NotContains(t, output+listing, "93.184.216.34")
		if wan {
			assert.Contains(t, listing, "image/jpeg")
			assert.Contains(t, output, frame)
		} else {
			assert.Contains(t, listing, "image/png")
			assert.NotContains(t, output, "last_frame_url")
		}
		assert.Equal(t, source+"-frame", send("owner", frame, "", 200))
		send("sibling", frame, "", 404)
	}
	id := submit("owner", text)
	assert.JSONEq(t, text, originalBody)
	service.RunTaskPollingOnce(t.Context(), nil)
	video := "/v1/videos/" + id
	assert.Contains(t, send("owner", video, "", 200), `"status":"completed"`)
	assert.Equal(t, "personal-video", send("owner", video+"/content", "", 200))
	send("sibling", video, "", 400)
	send("sibling", video+"/content", "", 404)
	send("sibling", "/v1/tasks/"+id, "", 404)
	var balance model.User
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	assert.Equal(t, user.Quota, balance.Quota)
	assert.Zero(t, official)
	fallback = true
	send("owner", "/v1/tasks/"+id+"/artifacts/last_frame/content", "", 404)
	parent := submit("owner", strings.Replace(strings.Replace(silent, seed20, seed25, 1), `"metadata":`, `"seed":-1,"draft":false,"return_last_frame":true,"watermark":false,"execution_expires_after":3600,"metadata":`, 1))
	stagedParent, found, err := model.GetByTaskId(user.Id, parent)
	require.NoError(t, err)
	require.True(t, found)
	// A channel edit between submission and polling must apply immediately.
	jimengChannel.SetSetting(dto.ChannelSettings{TaskPluginKey: service.JimengCLI, JimengMaxInFlight: new(7)})
	require.NoError(t, jimengChannel.Update())
	model.InitChannelCache()
	expectedLimit = "7"
	service.RunTaskPollingOnce(t.Context(), nil)
	require.Equal(t, 1, official)
	// Simulate a crash after child creation and an offline bridge. A final
	// parent poll must not depend on the old channel or its persisted reply.
	stagedParent.SubmitTime = time.Now().Add(-96 * time.Hour).Unix()
	require.NoError(t, stagedParent.Update())
	constant.TaskQueryLimit = 1
	t.Setenv("JIMENG_CLI_URL", "")
	for range 4 {
		service.RunTaskPollingOnce(t.Context(), nil)
	}
	t.Setenv("JIMENG_CLI_URL", privateURL)
	constant.TaskQueryLimit = 10
	assert.Equal(t, 2, polls)
	assert.Equal(t, 1, claimed)
	assert.Equal(t, 1, official)
	completed := send("owner", "/v1/videos/"+parent, "", 200)
	assert.Contains(t, completed, `"status":"completed"`)
	assert.Contains(t, completed, `"seconds":"6"`)
	assert.NotContains(t, completed, "official.mp4")
	assert.Equal(t, "official-video", send("owner", "/v1/videos/"+parent+"/content", "", 200))
	send("sibling", "/v1/videos/"+parent+"/content", "", 404)
	assert.JSONEq(t, `{"model":"doubao-seedance-2-5-260628","content":[{"type":"text","text":"water"}],"duration":6,"resolution":"1080p","ratio":"9:16","generate_audio":false,"watermark":false,"return_last_frame":true,"execution_expires_after":3600}`, officialBody)
	checkFrame(parent, false, "official")
	task, found, err := model.GetByTaskId(user.Id, parent)
	require.NoError(t, err)
	require.True(t, found)
	assert.Zero(t, task.Quota)
	child, found, err := service.JimengOfficialTask(task)
	require.NoError(t, err)
	require.True(t, found)
	require.NotNil(t, child.PrivateData.Execution)
	assert.Equal(t, "seedance-check", child.PrivateData.Execution.UsageRef)
	assert.Equal(t, common.QuotaRound(0.01*common.QuotaPerUnit), child.Quota)
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	assert.Equal(t, user.Quota-child.Quota, balance.Quota)
	send("sibling", "/v1/responses/resp_"+strings.TrimPrefix(child.TaskID, "task_"), "", 404)
	publicVideo := submit("sibling", silent)
	assert.Contains(t, officialBody, `"generate_audio":false`)
	direct := submit("owner", strings.Replace(text, `"ratio":"9:16"`, `"ratio":"9:16","seed":0,"generate_audio":false`, 1))
	send("sibling", "/v1/videos/"+direct, "", 400)
	send("sibling", "/v1/responses/resp_"+strings.TrimPrefix(direct, "task_"), "", 404)
	assert.Contains(t, officialBody, `"generate_audio":false`)
	assert.Contains(t, officialBody, `"seed":0`)
	assert.Equal(t, 2, staged)
	assert.Equal(t, 3, official)

	service.RunTaskPollingOnce(t.Context(), nil)
	assert.Contains(t, send("sibling", "/v1/tasks/"+publicVideo+"/artifacts", "", 200), "?access=")
	artifact := "/v1/tasks/" + direct + "/artifacts"
	content := artifact + "/video/content"
	projected := send("owner", artifact, "", 200)
	assert.Contains(t, projected, "https://relay.example.com"+content)
	assert.NotContains(t, projected, "?access=")
	response := send("owner", "/v1/responses/resp_"+strings.TrimPrefix(direct, "task_"), "", 200)
	assert.Contains(t, response, "https://relay.example.com"+content)
	assert.NotContains(t, response, "?access=")
	assert.Equal(t, "official-video", send("owner", content, "", 200))
	send("sibling", content, "", 404)
	send("sibling", artifact, "", 404)
	signature, err := service.IssueTaskArtifactAccess(direct, "video")
	require.NoError(t, err)
	send("sibling", content+"?access="+signature, "", 404)
	// Without a hint or a visual input there is nothing to check at the bridge.
	for _, name := range []string{seed20, seed25} {
		body := strings.Replace(text, seed20, name, 1)
		submit("owner", strings.Replace(body, `"ratio":"9:16"`, "", 1))
		assert.NotContains(t, officialBody, `"ratio"`)
		assert.Contains(t, officialBody, name)
	}
	assert.Equal(t, 5, official)
	assert.Equal(t, 2, staged)

	// A response from another task cannot authorize a paid submission, even
	// when the model and credentials match the original request.
	wrong := submit("owner", text)
	originalBody = strings.Replace(originalBody, "water", "different", 1)
	service.RunTaskPollingOnce(t.Context(), nil)
	assert.Contains(t, send("owner", "/v1/videos/"+wrong, "", 200), `"status":"failed"`)
	assert.Equal(t, 5, official)
	// Only the official child refunds a failed fallback. Remove the bridge
	// while it is running and ensure recovery does not resubmit either leg.
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	beforeFailure := balance.Quota
	failOfficial = true
	rejected := submit("owner", text)
	service.RunTaskPollingOnce(t.Context(), nil)
	require.Equal(t, 6, official)
	t.Setenv("JIMENG_CLI_URL", "")
	for range 3 {
		service.RunTaskPollingOnce(t.Context(), nil)
	}
	t.Setenv("JIMENG_CLI_URL", privateURL)
	assert.Contains(t, send("owner", "/v1/videos/"+rejected, "", 200), `"status":"failed"`)
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	assert.Equal(t, beforeFailure, balance.Quota)
	failOfficial, fallback = false, false
	// A missing configuration on any one model must not reuse a sibling price.
	delete(variants, "jimeng-cli::happywan")
	pricing(variants)
	send("owner", "/v1/videos", strings.Replace(text, seed20, "happywan", 1), 400)
	variants["jimeng-cli::happywan"] = `tier("jimeng_free", 0)`
	pricing(variants)
	// Silent requests still use the personal channel on every supported model.
	for _, name := range personal {
		body := strings.Replace(strings.Replace(silent, seed20, name, 1), "1080p", "720p", 1)
		if name != "happywan" {
			body = strings.Replace(body, `"ratio":`, `"execution_expires_after":3600,"ratio":`, 1)
		}
		id := submit("owner", body)
		assert.JSONEq(t, body, originalBody)
		service.RunTaskPollingOnce(t.Context(), nil)
		got, found, err := model.GetByTaskId(user.Id, id)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, service.JimengCLI, string(got.Platform))
		assert.Zero(t, got.Quota)
		assert.True(t, got.PrivateData.TokenBound)
		assert.Equal(t, "personal-video", send("owner", "/v1/videos/"+id+"/content", "", 200))
		send("sibling", "/v1/videos/"+id+"/content", "", 404)
	}
	for _, name := range personal {
		extra := `"seed":-1,"draft":false`
		if name == "happywan" {
			extra = `"reference_task_type":"auto"`
		}
		ref := fmt.Sprintf(`{"model":%q,"prompt":"water","seconds":6,"size":"1280x720","metadata":{%s,"audio":false,"watermark":false,"return_last_frame":true}}`, name, extra)
		id := submit("owner", ref)
		require.JSONEq(t, fmt.Sprintf(`{"model":%q,"prompt":"water","seconds":6,"size":"720p","metadata":{"ratio":"16:9","generate_audio":false,"watermark":false,"return_last_frame":true}}`, name), originalBody)
		service.RunTaskPollingOnce(t.Context(), nil)
		checkFrame(id, name == "happywan", "personal")
	}
	submitForm := func(fields map[string]string, firstFrame string) {
		t.Helper()
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		for key, value := range fields {
			require.NoError(t, writer.WriteField(key, value))
		}
		if firstFrame != "" {
			part, err := writer.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="input_reference"; filename="first.png"`}, "Content-Type": {"image/png"}})
			require.NoError(t, err)
			_, err = part.Write([]byte(firstFrame))
			require.NoError(t, err)
		}
		require.NoError(t, writer.Close())
		req := httptest.NewRequest(http.MethodPost, "/v1/videos", &form)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		req.Header.Set("Authorization", "Bearer sk-owner")
		out := httptest.NewRecorder()
		engine.ServeHTTP(out, req)
		require.Equal(t, 200, out.Code, out.Body.String())
	}
	for _, fields := range []map[string]string{
		{"ratio": "9:16", "generate_audio": "false"},
		{"ratio": "9:16", "seed": "-1", "draft": "false", "audio": "false", "return_last_frame": "false"},
		{"metadata_json": `{"ratio":"9:16","generate_audio":false}`},
	} {
		fields["model"], fields["prompt"], fields["seconds"], fields["size"] = seed20, "water", "6", "1080p"
		submitForm(fields, "")
		assert.JSONEq(t, silent, originalBody)
		service.RunTaskPollingOnce(t.Context(), nil)
	}
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	assert.Equal(t, beforeFailure, balance.Quota)
	assert.Equal(t, 6, official)
	fallback = true
	fallbackReason = "reference_unsupported"
	// A paid HappyWan retry must reach Bailian once, preserve the original
	// task ID, and report output seconds only, even for a video reference.
	const wan = `{"model":"happywan","prompt":"water","seconds":6,"size":"720*1280","audio":false,"reference_task_type":"auto","watermark":false,"return_last_frame":true,"metadata":{"ratio":"9:16","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://cdn.example.org/clip"}}]}}`
	parent = submit("owner", wan)
	startClaims := claimed
	service.RunTaskPollingOnce(t.Context(), nil)
	require.Equal(t, 7, official)
	// Redirect new traffic to the official channel while the Alibaba child
	// is still running. The parent must not need the bridge to finish.
	owner, err := model.GetTokenByIds(41, user.Id)
	require.NoError(t, err)
	groups := owner.AutoGroups
	require.NoError(t, owner.SetAutoGroups([]string{"default"}))
	require.NoError(t, model.DB.Model(owner).Update("auto_groups", owner.AutoGroups).Error)
	t.Setenv("JIMENG_CLI_URL", "")
	for range 3 {
		service.RunTaskPollingOnce(t.Context(), nil)
	}
	assert.Equal(t, 7, official)
	assert.Equal(t, startClaims+1, claimed)
	assert.JSONEq(t, `{"model":"happywan","input":{"prompt":"water","media":[{"type":"reference_video","url":"https://cdn.example.org/clip"}]},"parameters":{"duration":6,"resolution":"720P","ratio":"9:16","audio":false,"watermark":false,"return_last_frame":true}}`, officialBody)
	checkFrame(parent, true, "official")
	video = "/v1/videos/" + parent
	completed = send("owner", video, "", 200)
	assert.Contains(t, completed, `"id":"`+parent+`"`)
	assert.Contains(t, completed, `"seconds":"5.5"`)
	assert.Contains(t, completed, `"size":"720p"`)
	assert.NotContains(t, completed, "official.mp4")
	assert.Equal(t, "official-video", send("owner", video+"/content", "", 200))
	send("sibling", video+"/content", "", 404)
	task, found, err = model.GetByTaskId(user.Id, parent)
	require.NoError(t, err)
	require.True(t, found)
	assert.Zero(t, task.Quota)
	child, found, err = service.JimengOfficialTask(task)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "alibaba", string(child.Platform))
	assert.Equal(t, common.QuotaRound(0.02*common.QuotaPerUnit), child.Quota)
	require.NoError(t, model.DB.First(&balance, user.Id).Error)
	assert.Equal(t, beforeFailure-child.Quota, balance.Quota)
	t.Setenv("JIMENG_CLI_URL", privateURL)
	// A newly healthy bridge must not re-enable a group that was removed.
	beforeStaged := staged
	submit("owner", wan)
	assert.Equal(t, 8, official)
	assert.Equal(t, beforeStaged, staged)
	assert.Equal(t, "official-video", send("owner", video+"/content", "", 200))
	require.NoError(t, model.DB.Model(owner).Update("auto_groups", groups).Error)
	task.Properties.OriginModelName = seed25
	_, _, err = service.JimengOfficialTask(task)
	assert.ErrorContains(t, err, "invalid official task binding")
	// Valid vendor-only options and short clips must go directly to Bailian.
	for _, request := range []string{
		`{"model":"happywan","prompt":"water","seconds":2,"metadata":{"ratio":"16:9","generate_audio":false}}`,
		`{"model":"happywan","prompt":"water","seconds":4,"metadata":{"ratio":"16:9","content":[{"type":"image_url","role":"last_frame","image_url":{"url":"https://cdn.example.org/frame.png"}}]}}`,
		`{"model":"happywan","prompt":"water","seconds":4,"metadata":{"reference_task_type":"extend","ratio":"adaptive","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://cdn.example.org/clip.mp4"}}]}}`,
		`{"model":"happywan","prompt":"water","metadata":{"reference_task_type":"edit","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://cdn.example.org/clip.mp4"}}]}}`,
	} {
		id := submit("owner", request)
		assert.Contains(t, officialBody, `"model":"happywan"`)
		send("sibling", "/v1/videos/"+id, "", 400)
	}
	assert.Equal(t, beforeStaged, staged)
	assert.Contains(t, officialBody, `"reference_task_type":"edit"`)

	// LiteLLM sends the expiry as a top-level form field alongside Cube's
	// metadata_json. A paid replay must preserve both on the Ark request.
	const flash = "doubao-seedance-2-6-flash-261215"
	const image = `{"type":"image_url","role":"reference_image","image_url":{"url":"data:image/png;base64,aQ=="}}`
	const clip = `{"type":"video_url","role":"reference_video","video_url":{"url":"https://cdn.example.org/clip.mp4"}}`
	const reference = `"omni_reference_task_type":"reference","ratio":"9:16","generate_audio":true,"content":[` + image + `]`
	startStaged, startOfficial := staged, official
	submitForm(map[string]string{"model": flash, "prompt": "drive", "size": "720p", "seconds": "8", "execution_expires_after": "3600", "metadata_json": "{" + reference + "}"}, "")
	require.Equal(t, startStaged+1, staged)
	assert.Equal(t, startOfficial, official)
	assert.JSONEq(t, `{"model":"`+flash+`","prompt":"drive","seconds":8,"size":"720p","metadata":{"execution_expires_after":3600,`+reference+`}}`, originalBody)
	for range 3 {
		service.RunTaskPollingOnce(t.Context(), nil)
	}
	assert.Equal(t, startOfficial+1, official)
	assert.JSONEq(t, `{"model":"`+flash+`","omni_reference_task_type":"reference","execution_expires_after":3600,"duration":8,"resolution":"720p","ratio":"9:16","generate_audio":true,"content":[`+image+`,{"type":"text","text":"drive"}]}`, officialBody)
	for _, tc := range []struct{ mode, refs, seconds, duration string }{
		{"edit", clip + "," + image, "", ""},
		{"extend", clip, "4", `"duration":4,`},
	} {
		fields := map[string]string{"model": flash, "prompt": "drive", "size": "720p",
			"metadata_json": `{"omni_reference_task_type":"` + tc.mode + `","ratio":"adaptive","generate_audio":false,"content":[` + tc.refs + `]}`}
		if tc.seconds != "" {
			fields["seconds"] = tc.seconds
		}
		submitForm(fields, "")
		assert.JSONEq(t, `{"model":"`+flash+`","omni_reference_task_type":"`+tc.mode+`",`+tc.duration+`"resolution":"720p","ratio":"adaptive","generate_audio":false,"content":[`+tc.refs+`,{"type":"text","text":"drive"}]}`, officialBody)
	}
	assert.Equal(t, startOfficial+3, official)
	assert.Equal(t, startStaged+1, staged)

	// Cube sends the first frame as a file and the last one in metadata.
	// A paid retry must preserve the adaptive ratio, both frames and silence.
	const firstFrame = `{"type":"image_url","role":"first_frame","image_url":{"url":"data:image/png;base64,YQ=="}}`
	const lastFrame = `{"type":"image_url","role":"last_frame","image_url":{"url":"data:image/png;base64,Yg=="}}`
	const frameMetadata = `{"ratio":"adaptive","generate_audio":false,"content":[` + lastFrame + `]}`
	const stagedFrames = `{"ratio":"adaptive","generate_audio":false,"content":[` + firstFrame + `,` + lastFrame + `]}`
	const wanReference = `{"reference_task_type":"reference","ratio":"9:16","generate_audio":false,"content":[` + image + `,` + clip + `]}`
	const adaptiveReference = `{"reference_task_type":"reference","ratio":"adaptive","content":[` + image + `,` + clip + `]}`
	const unframedReference = `{"execution_expires_after":7200,"omni_reference_task_type":"reference","content":[` + image + `]}`
	fallbackReason = "frame_ratio_unsupported"
	for _, tc := range []struct{ model, first, metadata, stagedMetadata, upstream string }{
		{flash, "a", frameMetadata, stagedFrames,
			`{"model":"` + flash + `","duration":10,"resolution":"720p","ratio":"adaptive","generate_audio":false,"content":[` + firstFrame + `,` + lastFrame + `,{"type":"text","text":"drive"}]}`},
		{"happywan", "a", frameMetadata, stagedFrames,
			`{"model":"happywan","input":{"prompt":"drive","media":[{"type":"first_frame","url":"data:image/png;base64,YQ=="},{"type":"last_frame","url":"data:image/png;base64,Yg=="}]},"parameters":{"duration":10,"resolution":"720P","ratio":"adaptive","audio":false}}`},
		{"happywan", "", wanReference, wanReference,
			`{"model":"happywan","input":{"prompt":"drive","media":[{"type":"reference_image","url":"data:image/png;base64,aQ=="},{"type":"reference_video","url":"https://cdn.example.org/clip.mp4"}]},"parameters":{"duration":10,"resolution":"720P","ratio":"9:16","reference_task_type":"reference","audio":false}}`},
		{"happywan", "", adaptiveReference, adaptiveReference,
			`{"model":"happywan","input":{"prompt":"drive","media":[{"type":"reference_image","url":"data:image/png;base64,aQ=="},{"type":"reference_video","url":"https://cdn.example.org/clip.mp4"}]},"parameters":{"duration":10,"resolution":"720P","ratio":"adaptive","reference_task_type":"reference"}}`},
		{flash, "", unframedReference, unframedReference,
			`{"model":"` + flash + `","duration":10,"resolution":"720p","execution_expires_after":7200,"omni_reference_task_type":"reference","content":[` + image + `,{"type":"text","text":"drive"}]}`},
	} {
		startStaged, startOfficial = staged, official
		submitForm(map[string]string{"model": tc.model, "prompt": "drive", "size": "720p", "seconds": "10", "metadata_json": tc.metadata}, tc.first)
		require.Equal(t, startStaged+1, staged)
		require.Equal(t, startOfficial, official)
		assert.JSONEq(t, `{"model":"`+tc.model+`","prompt":"drive","seconds":10,"size":"720p","metadata":`+tc.stagedMetadata+`}`, originalBody)
		for range 3 {
			service.RunTaskPollingOnce(t.Context(), nil)
		}
		assert.Equal(t, startOfficial+1, official)
		assert.JSONEq(t, tc.upstream, officialBody)
	}

	// Invalid or ambiguous expiry declarations bypass the bridge entirely.
	startStaged, startOfficial = staged, official
	for _, body := range []string{
		`{"model":"` + flash + `","prompt":"drive","seconds":6,"ratio":"9:16","execution_expires_after":3599}`,
		`{"model":"` + flash + `","prompt":"drive","seconds":6,"ratio":"9:16","execution_expires_after":3600,"metadata":{"execution_expires_after":7200}}`,
		`{"model":"happywan","prompt":"drive","seconds":6,"ratio":"9:16","execution_expires_after":3600}`,
	} {
		submit("owner", body)
	}
	submitForm(map[string]string{"model": flash, "prompt": "drive", "seconds": "6", "ratio": "9:16", "execution_expires_after": "3.6e3"}, "")
	assert.Equal(t, startStaged, staged)
	assert.Equal(t, startOfficial+4, official)

	beforeExpiry := official
	expired := submit("owner", text)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", 41).Update("expired_time", time.Now().Unix()-5).Error)
	service.RunTaskPollingOnce(t.Context(), nil)
	failed, found, err := model.GetByTaskId(user.Id, expired)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), failed.Status)
	assert.Equal(t, beforeExpiry, official)

	// The shared-model check applies even with the personal channel off.
	// Official requests must still use the existing model-level expressions
	// without requiring a per-plugin override for any of these models.
	t.Setenv("JIMENG_CLI_URL", "")
	const modesKey = "billing_setting.billing_mode"
	const exprsKey = "billing_setting.billing_expr"
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{modesKey: saved[modesKey], exprsKey: saved[exprsKey]}))
	})
	modes, exprs := map[string]string{}, map[string]string{}
	for _, name := range personal {
		modes[name] = billing_setting.BillingModeTieredExpr
		exprs[name] = `u("resolution") == "720p" && u("video_input") == "none" ? tier("text", u("tokens") * 5 / 1000000) : tier("video", u("tokens") * 3 / 1000000)`
	}
	exprs["happywan"] = `u("resolution") == "720P" ? tier("720P", u("seconds") * 0.01) : tier("other", u("seconds") * 0.02)`
	modeJSON, err := common.Marshal(modes)
	require.NoError(t, err)
	exprJSON, err := common.Marshal(exprs)
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{modesKey: string(modeJSON), exprsKey: string(exprJSON)}))
	pricing(map[string]string{})
	beforeStaged = staged
	for _, name := range personal {
		body := strings.Replace(strings.Replace(text, seed20, name, 1), "1080p", "720p", 1)
		id := submit("sibling", body)
		task, found, err := model.GetByTaskId(user.Id, id)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, service.JimengOfficialPlugin(name), string(task.Platform))
		require.NotNil(t, task.PrivateData.BillingContext)
		require.NotNil(t, task.PrivateData.BillingContext.TieredSnapshot)
		assert.Equal(t, exprs[name], task.PrivateData.BillingContext.TieredSnapshot.ExprString)
		assert.Positive(t, task.Quota, name)
	}
	assert.Equal(t, beforeStaged, staged)
	assert.Equal(t, beforeExpiry+len(personal), official)

	t.Run("shared channel in the official group", func(t *testing.T) {
		t.Setenv("JIMENG_CLI_TOKEN_ID", "")
		t.Setenv("JIMENG_CLI_URL", privateURL)
		pricing(variants)
		fallback = false
		var shared model.Channel
		require.NoError(t, model.DB.Where("name = ?", service.JimengCLI).First(&shared).Error)
		shared.Group, shared.Priority = "default", common.GetPointer(int64(1))
		require.NoError(t, shared.Update())
		model.InitChannelCache()
		for _, key := range []string{"first", "second"} {
			token := model.Token{UserId: user.Id, Key: key, Group: "default", RemainQuota: user.Quota, ExpiredTime: -1,
				ModelLimitsEnabled: true, ModelLimits: seed20 + ",happywan"}
			require.NoError(t, model.DB.Create(&token).Error)
		}
		before := staged
		submit("first", silent)
		assert.Equal(t, before, staged)
		t.Setenv("JIMENG_CLI_SHARED", "invalid")
		assert.False(t, service.JimengEnabledForToken(42))
		t.Setenv("JIMENG_CLI_SHARED", "true")
		assert.False(t, service.JimengEnabledForToken(0))
		t.Setenv("JIMENG_CLI_TOKEN_ID", "42")
		assert.False(t, service.JimengEnabledForToken(42))
		assert.False(t, service.JimengEnabledForToken(43))
		t.Setenv("JIMENG_CLI_TOKEN_ID", "")
		send("first", "/v1/videos", strings.Replace(silent, seed20, seed25, 1), http.StatusForbidden)
		send("owner", "/v1/videos", silent, http.StatusUnauthorized)
		for _, key := range []string{"first", "second"} {
			id := submit(key, silent)
			service.RunTaskPollingOnce(t.Context(), nil)
			got, found, err := model.GetByTaskId(user.Id, id)
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, service.JimengCLI, string(got.Platform))
			assert.Zero(t, got.Quota)
			assert.True(t, got.PrivateData.TokenBound)
			path := "/v1/videos/" + id + "/content"
			assert.Equal(t, "personal-video", send(key, path, "", 200))
			if key == "first" {
				send("second", path, "", 404)
			}
		}
		assert.Equal(t, before+2, staged)
		beforeOfficial := official
		direct := submit("second", strings.Replace(silent, `"ratio"`, `"seed":0,"ratio"`, 1))
		assert.Equal(t, beforeOfficial+1, official)
		assert.Equal(t, before+2, staged)
		fallback = true
		parent := submit("second", wan)
		for range 3 {
			service.RunTaskPollingOnce(t.Context(), nil)
		}
		assert.Equal(t, beforeOfficial+2, official)
		assert.Contains(t, officialBody, `"model":"happywan"`)
		assert.Contains(t, send("second", "/v1/tasks/"+direct+"/artifacts", "", 200), "?access=")
		path := "/v1/tasks/" + parent + "/artifacts/last_frame/content"
		t.Setenv("JIMENG_CLI_SHARED", "false")
		assert.Equal(t, "official-frame", send("second", path, "", 200))
		send("first", path, "", 404)
		send("first", "/v1/videos/task_jm_"+strings.TrimPrefix(parent, "task_")+"/content", "", 404)
	})
}
