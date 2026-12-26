package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const JimengCLI = constant.TaskPlatformJimengCLI
const officialPrefix = "task_jm_"

// The bridge must be configured independently of channel data. Never allow a
// plugin or a client's URL to select an internal destination or redirect.
func JimengURL() string {
	raw := os.Getenv("JIMENG_CLI_URL")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || raw != u.Scheme+"://"+u.Host {
		return ""
	}
	return raw
}

// JimengEnabledForToken is an extra routing gate after normal token, group and
// model checks. Conflicting settings must never broaden an existing rollout.
func JimengEnabledForToken(tokenID int) bool {
	if tokenID <= 0 {
		return false
	}
	owner := os.Getenv("JIMENG_CLI_TOKEN_ID")
	switch os.Getenv("JIMENG_CLI_SHARED") {
	case "true":
		return owner == ""
	case "", "false":
		return owner == strconv.Itoa(tokenID)
	default:
		return false
	}
}

var JimengClient = &http.Client{
	Timeout:       40 * time.Second,
	Transport:     &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func JimengReady(c *gin.Context) bool {
	if !JimengEnabledForToken(c.GetInt("token_id")) || JimengURL() == "" || c.Request.URL.Path != "/v1/videos" {
		return false
	}
	const checked = "jimeng_bridge_ready"
	if v, ok := c.Get(checked); ok {
		return v == true
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, JimengURL()+"/ready", nil)
	if err != nil {
		return false
	}
	resp, err := JimengClient.Do(req)
	ready := false
	if err == nil {
		resp.Body.Close()
		ready = resp.StatusCode == http.StatusNoContent
	}
	c.Set(checked, ready)
	return ready
}

// JimengOfficialPlugin pins paid replays to the original model's provider.
// Unknown models must never be retried against a default provider.
func JimengOfficialPlugin(name string) string {
	switch name {
	case "doubao-seedance-2-0-260128", "doubao-seedance-2-0-fast-260128", "doubao-seedance-2-0-mini-260615",
		"doubao-seedance-2-5-260628", "doubao-seedance-2-5-flash-261115",
		"doubao-seedance-2-6-261215", "doubao-seedance-2-6-flash-261215":
		return "doubao"
	case "happywan":
		return "alibaba"
	default:
		return ""
	}
}

// Always protect the bridge job and its internal replay. Only a dedicated
// token changes the download policy of direct official requests.
func BindPersonalVideoToken(task *model.Task) bool {
	if task.Platform == JimengCLI {
		return true
	}
	plugin := JimengOfficialPlugin(task.Properties.OriginModelName)
	if plugin == "" || string(task.Platform) != plugin {
		return false
	}
	dedicated := os.Getenv("JIMENG_CLI_TOKEN_ID") != "" && JimengEnabledForToken(task.PrivateData.TokenId)
	return dedicated || strings.HasPrefix(task.TaskID, officialPrefix)
}

// API tokens can share a New API user. Neither a sibling token nor an
// anonymous artifact signature grants access to a personal generation.
func TaskTokenAllowed(task *model.Task, tokenID int) bool {
	if task == nil {
		return false
	}
	if !task.PrivateData.TokenBound && task.Platform != JimengCLI {
		return true
	}
	return tokenID > 0 && tokenID == task.PrivateData.TokenId
}

func GetTokenTask(c *gin.Context, id string) (*model.Task, bool, error) {
	task, ok, err := model.GetByTaskId(c.GetInt("id"), id)
	if ok && !TaskTokenAllowed(task, c.GetInt("token_id")) {
		return nil, false, nil
	}
	return task, ok, err
}

// Bind a later paid replay to the exact bytes sent to the bridge, after
// multipart references have been resolved. Keep only the digest in New API.
func JimengRequestState(body io.Reader) ([]byte, error) {
	reader, ok := body.(io.ReadSeeker)
	if !ok {
		return nil, errors.New("unverifiable Jimeng submission")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, reader); err != nil {
		return nil, err
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return common.Marshal(map[string]string{"request_sha256": hex.EncodeToString(digest.Sum(nil))})
}

// The POST only stages the job. Recover a dropped acknowledgement by reading
// the existing record. Never resend the original POST on a transport failure.
func RecoverJimengSubmission(ctx context.Context, id, key string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, JimengURL()+"/jobs/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	return JimengClient.Do(req)
}

// Only this process can mark an internal replay. It traverses the normal
// authentication, pricing, reservation and persistence path exactly once.
type officialReplay struct{}

var JimengOfficialHandler http.Handler

func JimengReplayID(ctx context.Context) string {
	id, _ := ctx.Value(officialReplay{}).(string)
	return id
}

func officialID(task *model.Task) string {
	return officialPrefix + strings.TrimPrefix(task.TaskID, "task_")
}

func JimengOfficialTask(parent *model.Task) (*model.Task, bool, error) {
	plugin := JimengOfficialPlugin(parent.Properties.OriginModelName)
	child, found, err := model.GetByTaskId(parent.UserId, officialID(parent))
	if found && (plugin == "" || string(child.Platform) != plugin || child.Properties.OriginModelName != parent.Properties.OriginModelName || child.PrivateData.TokenId != parent.PrivateData.TokenId) {
		return nil, false, errors.New("invalid official task binding")
	}
	return child, found, err
}

func jimengFallback(ctx context.Context, task *model.Task, baseURL, key string, body []byte, result *relaycommon.TaskInfo) error {
	var state struct{ ID, Status, Reason string }
	if common.Unmarshal(body, &state) != nil || state.Status != "fallback" {
		return nil
	}
	allowed := []string{"insufficient_credits", "login_unavailable", "technical_failure", "frame_ratio_unsupported", "reference_unsupported"}
	if state.ID != task.TaskID || !slices.Contains(allowed, state.Reason) {
		result.Status = model.TaskStatusFailure
		result.Reason = "Unconfirmed Jimeng failure"
		return nil
	}
	child, found, err := JimengOfficialTask(task)
	if err != nil {
		return err
	}
	if !found {
		if JimengOfficialHandler == nil || JimengOfficialPlugin(task.Properties.OriginModelName) == "" || !JimengEnabledForToken(task.PrivateData.TokenId) || baseURL == "" || baseURL != JimengURL() {
			result.Status = model.TaskStatusFailure
			result.Reason = "Official fallback is not configured"
			return nil
		}
		token, err := model.GetTokenByIds(task.PrivateData.TokenId, task.UserId)
		if err != nil || token == nil || len(token.GetIpLimits()) > 0 {
			result.Status = model.TaskStatusFailure
			result.Reason = "Official fallback requires a valid unrestricted source IP"
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/jobs/"+url.PathEscape(task.TaskID)+"/claim", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := JimengClient.Do(req)
		if err != nil {
			return errors.New("official fallback claim unavailable")
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return errors.New("official fallback pending reconciliation")
		}
		const limit = 96 << 20
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		var payload struct{ Model string }
		var saved struct {
			Digest string `json:"request_sha256"`
		}
		sum := sha256.Sum256(b)
		if err != nil || len(b) > limit || common.Unmarshal(task.PrivateData.PluginState, &saved) != nil || saved.Digest != hex.EncodeToString(sum[:]) ||
			common.Unmarshal(b, &payload) != nil || payload.Model != task.Properties.OriginModelName {
			result.Status = model.TaskStatusFailure
			result.Reason = "Invalid official fallback payload"
			return nil
		}
		replayCtx, cancel := context.WithTimeout(context.WithValue(ctx, officialReplay{}, officialID(task)), 4*time.Minute)
		defer cancel()
		replay, err := http.NewRequestWithContext(replayCtx, http.MethodPost, "/v1/videos", bytes.NewReader(b))
		if err != nil {
			return err
		}
		replay.RequestURI = "/v1/videos"
		replay.Header.Set("Authorization", "Bearer sk-"+token.Key)
		replay.Header.Set("Content-Type", "application/json")
		if e := task.PrivateData.Execution; e != nil {
			replay.Header.Set(common.UsageTagKey, e.UsageTag)
			replay.Header.Set(common.UsageRefKey, e.UsageRef)
		}
		output := httptest.NewRecorder()
		JimengOfficialHandler.ServeHTTP(output, replay)
		child, found, err = JimengOfficialTask(task)
		if err != nil {
			return err
		}
		if !found {
			result.Status = model.TaskStatusFailure
			result.Reason = "Official video submission failed (HTTP " + strconv.Itoa(output.Code) + ")"
			return nil
		}
	}
	// Only followJimengOfficial can project the artifacts the provider
	// actually returned. Even an immediately completed child goes through it.
	if child.Status != model.TaskStatusSuccess {
		projectOfficialStatus(child, result)
	}
	return nil
}

func projectOfficialStatus(child *model.Task, result *relaycommon.TaskInfo) {
	result.Status = string(child.Status)
	if child.Status == model.TaskStatusNotStart || child.Status == model.TaskStatusSubmitted {
		result.Status = model.TaskStatusInProgress
	}
	result.Progress = child.Progress
	result.Reason = child.FailReason
}

// A paid child is authoritative even if the relay crashed before storing the
// fallback response or the original bridge has since been decommissioned.
// Never copy its upstream URL, credentials or usage into the free parent.
func followJimengOfficial(ctx context.Context, parent, child *model.Task) {
	var projection struct {
		Status        string  `json:"status"`
		Duration      float64 `json:"duration,omitempty"`
		Resolution    string  `json:"resolution,omitempty"`
		LastFrameMIME string  `json:"last_frame_mime,omitempty"`
	}
	_ = common.Unmarshal(parent.Data, &projection)
	var frameMIME string
	if child.Status == model.TaskStatusSuccess {
		if child.Platform == "alibaba" {
			// HappyWan's total duration includes the reference video. Only
			// expose the output duration, which may include partial seconds.
			usage := gjson.GetBytes(child.Data, "usage")
			duration := usage.Get("output_video_duration")
			if !duration.Exists() {
				duration = usage.Get("video_duration")
			}
			if duration.Type == gjson.Number && duration.Float() > 0 {
				projection.Duration = duration.Float()
			}
			size := strings.TrimSuffix(strings.ToLower(usage.Get("SR").String()), "p")
			if size == "480" || size == "720" || size == "1080" {
				projection.Resolution = size + "p"
			}
			frame := strings.TrimSpace(gjson.GetBytes(child.Data, "output.last_frame_url").String())
			if strings.HasPrefix(frame, "https://") || strings.HasPrefix(frame, "http://") {
				frameMIME = "image/jpeg"
			}
		} else {
			_ = common.Unmarshal(child.Data, &projection)
			if strings.TrimSpace(gjson.GetBytes(child.Data, "content.last_frame_url").String()) != "" {
				frameMIME = "image/png"
			}
		}
	}
	projection.Status = "fallback"
	projection.LastFrameMIME = frameMIME
	data, err := common.Marshal(projection)
	if err != nil {
		return
	}
	result := &relaycommon.TaskInfo{}
	projectOfficialStatus(child, result)
	applyVideoTaskResult(ctx, GetTaskAdaptorFunc(JimengCLI), parent, result, data)
}
