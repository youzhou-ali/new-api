package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testID = "task_12345678901234567890123456789012"
const testPayload = `{"model":"doubao-seedance-2-0-260128","prompt":"a drop of water","seconds":5,"size":"720p","metadata":{"ratio":"16:9"}}`

func bridgeForTest(t *testing.T) *server {
	t.Helper()
	s, err := newServer(t.Context(), t.TempDir(), strings.Repeat("a", 40))
	require.NoError(t, err)
	s.project, s.owner = "canvas", "17"
	return s
}

func bridgeRequest(s *server, path, data, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/jobs/"+testID+path, strings.NewReader(data))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestSeedanceExecutionExpiry(t *testing.T) {
	s := bridgeForTest(t)
	const body = `{"model":"doubao-seedance-2-5-260628","prompt":"water","seconds":5,"size":"720p","metadata":{"ratio":"16:9","execution_expires_after":3600}}`
	for _, value := range []string{"3599", "259201", "3600.5", `"3600"`, "null", "true"} {
		invalid := strings.Replace(body, "3600", value, 1)
		assert.Equal(t, http.StatusBadRequest, bridgeRequest(s, "", invalid, s.key).Code, value)
	}
	assert.Equal(t, http.StatusBadRequest, bridgeRequest(s, "", strings.Replace(body, model25, happyWan, 1), s.key).Code)
	assert.Equal(t, http.StatusBadRequest, bridgeRequest(s, "", strings.Replace(body, "execution_expires_after", "unknown", 1), s.key).Code)
	require.Equal(t, http.StatusAccepted, bridgeRequest(s, "", body, s.key).Code)
	// A different valid expiry must not replace the request bound to this ID.
	assert.Equal(t, http.StatusConflict, bridgeRequest(s, "", strings.Replace(body, "3600", "259200", 1), s.key).Code)
	j, err := s.activate(testID, 0, 0)
	require.NoError(t, err)
	j.finish("fallback", "insufficient_credits")
	require.NoError(t, s.save(j))
	claim := bridgeRequest(s, "/claim", "", s.key)
	require.Equal(t, http.StatusOK, claim.Code)
	assert.Equal(t, body, claim.Body.String())
}

func TestSingleUseOfficialClaim(t *testing.T) {
	s := bridgeForTest(t)
	require.Equal(t, 401, bridgeRequest(s, "", testPayload, "bad").Code)
	require.Equal(t, 400, bridgeRequest(s, "", strings.Replace(testPayload, "720p", "auto", 1), s.key).Code)
	for range 2 {
		require.Equal(t, 202, bridgeRequest(s, "", testPayload, s.key).Code)
	}
	require.Equal(t, 409, bridgeRequest(s, "", strings.Replace(testPayload, "720p", "480p", 1), s.key).Code)
	b, err := os.ReadFile(s.path(testID, ".sealed"))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "drop of water")
	require.NoError(t, s.step())
	j, err := s.read(testID)
	require.NoError(t, err)
	assert.Equal(t, "staged", j.Status, "no credits before relay commit")
	require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
	require.Equal(t, 409, bridgeRequest(s, "/claim", "", s.key).Code)
	j.finish("fallback", "insufficient_credits")
	require.NoError(t, s.save(j))
	require.Equal(t, 401, bridgeRequest(s, "/claim", "", "wrong").Code)
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 4)
	for range cap(responses) {
		wg.Go(func() { responses <- bridgeRequest(s, "/claim", "", s.key) })
	}
	wg.Wait()
	close(responses)
	var codes []int
	for w := range responses {
		codes = append(codes, w.Code)
		if w.Code == 200 {
			assert.JSONEq(t, testPayload, w.Body.String())
		}
	}
	assert.ElementsMatch(t, []int{200, 409, 409, 409}, codes)
	restarted, err := newServer(t.Context(), s.dir, s.key)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.path(testID, ".sealed"), b, 0600))
	assert.Equal(t, 409, bridgeRequest(restarted, "/claim", "", s.key).Code)
}

func TestCreditReservationAndLostReceipt(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	// A run whose response is lost must be recovered by submit id after
	// restarting. The CLI process sees neither the channel nor the client key.
	const cli = `#!/bin/sh
set -eu
test -z "${JIMENG_BRIDGE_KEY:-}" || exit 1
shift 3
case "$1 $2" in
 "auth account") data='{"userId":17,"availableCredits":"1000"}';;
 "node create") data='{"node":{"nodeId":"n","generation":{"model":"seedance_2.0_vip","mode":"t2v","durationSeconds":5,"ratio":"16:9","resolution":"720p","outputCount":1}}}';;
 "node quote")
   # A transient quote failure before generation is safe to retry.
   if [ ! -f "$(dirname "$0")/quoted" ]; then
     touch "$(dirname "$0")/quoted"
     echo '{"ok":false,"error":{"code":40006}}'
     exit 1
   fi
   data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}' ;;
 "node confirm") data='{"creditCeiling":30,"creditConfirmationToken":"private"}';;
 "node run") echo run >> "$(dirname "$0")/runs"; echo '{"ok":false,"error":{"code":40008}}'; exit 1;;
 "operation status") data='{"state":"failed","resources":[{"state":"failed","serviceCode":20057}]}';;
 *) exit 2;;
esac
echo '{"ok":true,"data":'"$data"'}'
`
	require.NoError(t, os.WriteFile(s.binary, []byte(cli), 0700))
	t.Setenv("JIMENG_BRIDGE_KEY", s.key)
	s.daily = 30
	require.Equal(t, 202, bridgeRequest(s, "", testPayload, s.key).Code)
	require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
	require.NoError(t, s.step())
	first, err := s.read(testID)
	require.NoError(t, err)
	assert.NotEmpty(t, first.Submit)
	assert.Equal(t, "running", first.Status)
	assert.Equal(t, int64(30), first.Reserved)
	secondID := testID + "b"
	var req request
	require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
	_, err = s.enqueue(secondID, []byte(testPayload), req)
	require.NoError(t, err)
	_, err = s.activate(secondID, 0, 0)
	require.NoError(t, err)
	restart, err := newServer(t.Context(), s.dir, s.key)
	require.NoError(t, err)
	restart.binary, restart.project, restart.owner, restart.daily = s.binary, s.project, s.owner, s.daily
	require.NoError(t, restart.step())
	checked, err := restart.read(testID)
	require.NoError(t, err)
	assert.Equal(t, first.Submit, checked.Submit)
	assert.Equal(t, "invalid_reference_video_resolution", checked.Reason)
	assert.Equal(t, "failed", checked.Status)
	second, err := restart.read(secondID)
	require.NoError(t, err)
	assert.Equal(t, "budget_exceeded", second.Reason)
	assert.NoFileExists(t, s.path(testID, ".sealed"))
	calls, err := os.ReadFile(s.dir + "/runs")
	require.NoError(t, err)
	assert.Equal(t, "run\n", string(calls))
}

func TestModelAndMediaBoundaries(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "169.254.169.254", "100.64.0.1", "10.0.0.1", "::ffff:192.168.2.1", "::1", "fe80::1", "fd00::1"} {
		assert.False(t, publicIP(netip.MustParseAddr(host)), host)
	}
	assert.True(t, publicIP(netip.MustParseAddr("8.8.8.8")))
	var req request
	require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
	req.Metadata.Ratio = ""
	_, _, valid := req.spec()
	assert.False(t, valid, "no implicit landscape default")
	req.Metadata.Content = []material{{Type: "image_url", Role: "first_frame", Image: &source{URL: "https://cdn.example.org/frame.png"}}}
	_, _, valid = req.spec()
	assert.True(t, valid)
	req.Metadata.Ratio = "16:9"
	ref := &source{URL: "data:audio/wav;base64,AA=="}
	req.Metadata.Content = []material{{Type: "audio_url", Role: "reference_audio", Audio: ref}}
	_, _, ok := req.spec()
	assert.False(t, ok)
	req.Model = model25
	req.Seconds = 30
	_, mode, ok := req.spec()
	assert.True(t, ok)
	assert.Equal(t, "m2v", mode)
	req.Seconds = 31
	_, _, ok = req.spec()
	assert.False(t, ok)
	for _, code := range []int{0, 20057, 401, 403, -1, 500, 502, 503, 504, 40005, 40006, 40007, 40008} {
		j := job{}
		j.reject(code)
		assert.Equal(t, code >= 500 && code <= 504, j.Status == "fallback")
	}
}

func TestVideoProfiles(t *testing.T) {
	for _, tc := range []struct {
		id, model, size, excluded string
		seconds, images           int
		audioOnly                 bool
	}{
		{model20, "seedance_2.0_vip", "4k", "2k", 15, 9, false},
		{"doubao-seedance-2-0-fast-260128", "seedance_2.0_fast_vip", "480p", "1080p", 15, 9, false},
		{"doubao-seedance-2-0-mini-260615", "seedance_2.0_mini", "720p", "1080p", 15, 9, false},
		{model25, "seedance_2.5", "1080p", "4k", 30, 30, true},
		{"doubao-seedance-2-5-flash-261115", "seedance_2.5_flash", "480p", "1080p", 30, 10, true},
		{"doubao-seedance-2-6-261215", "seedance_2.6", "4k", "480p", 30, 30, true},
		{"doubao-seedance-2-6-flash-261215", "seedance_2.6_flash", "1080p", "480p", 30, 10, true},
		{happyWan, "dreamina_happywan", "1080p", "4k", 45, 50, false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			r := request{Model: tc.id, Size: tc.size, Seconds: tc.seconds, Prompt: "water"}
			r.Metadata.Ratio = "3:4"
			r.Metadata.Audio = new(false)
			model, mode, ok := r.spec()
			require.True(t, ok)
			assert.Equal(t, tc.model, model)
			assert.Equal(t, "t2v", mode)
			r.Size = tc.excluded
			_, _, ok = r.spec()
			assert.False(t, ok)
			r.Size = tc.size
			for _, seconds := range []int{3, tc.seconds + 1} {
				r.Seconds = seconds
				_, _, ok = r.spec()
				assert.False(t, ok)
			}
			r.Seconds = 4
			media := &source{URL: "https://cdn.example.org/test"}
			r.Metadata.Content = []material{{Type: "audio_url", Role: "reference_audio", Audio: media}}
			_, _, ok = r.spec()
			assert.Equal(t, tc.audioOnly, ok)
			r.Metadata.Content = nil
			image := material{Type: "image_url", Role: "reference_image", Image: media}
			for range tc.images {
				r.Metadata.Content = append(r.Metadata.Content, image)
			}
			_, mode, ok = r.spec()
			assert.True(t, ok)
			assert.Equal(t, "m2v", mode)
			r.Metadata.Content = append(r.Metadata.Content, image)
			_, _, ok = r.spec()
			assert.False(t, ok)
		})
	}
}

func TestAdaptiveFrameRatio(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
  "auth account") data='{"userId":17,"availableCredits":"1000"}';;
  "resource upload") data='{"resourceId":"frame"}';;
  "resource get") data='{"image":{"width":1054,"height":878}}';;
  "node create")
    echo "$@" > "$(dirname "$0")/draft"
    data='{"node":{"nodeId":"n","generation":{"model":"seedance_2.0_vip","mode":"first_last_frame","durationSeconds":5,"resolution":"720p","ratio":"16:9","outputCount":1,"references":[{"id":"frame"},{"id":"frame"}]}}}';;
  "node quote") data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}';;
  *) exit 2;;
esac
echo '{"ok":true,"data":'"$data"'}'
`), 0700))
	var req request
	require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
	req.Metadata.Ratio = "adaptive"
	_, _, valid := req.spec()
	assert.False(t, valid)
	image := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 512)
	src := &source{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(image))}
	req.Metadata.Content = []material{{Type: "image_url", Role: "reference_image", Image: src}}
	j := job{result: result{ID: testID}}
	_, reason := s.prepare(&j, req)
	assert.Equal(t, "frame_ratio_unsupported", reason)
	assert.NoFileExists(t, s.dir+"/draft")
	req.Metadata.Content[0].Role = "first_frame"
	_, _, valid = req.spec()
	require.True(t, valid)
	req.Metadata.Content = append(req.Metadata.Content, material{Type: "image_url", Role: "last_frame", Image: src})
	_, reason = s.prepare(&j, req)
	require.Empty(t, reason)
	args, err := os.ReadFile(s.dir + "/draft")
	require.NoError(t, err)
	assert.Contains(t, string(args), "--mode first_last_frame")
	assert.NotContains(t, string(args), "--ratio")
	req.Metadata.Ratio = "16:9"
	_, reason = s.prepare(&j, req)
	assert.Equal(t, "frame_ratio_unsupported", reason)
}

func TestAdaptivePromptRatio(t *testing.T) {
	for _, tc := range []struct {
		prompt, ratio string
		ok            bool
	}{
		{"竖屏 9：16，蓝色小车", "9:16", true},
		{"生成一条 9:16 的竖屏视频", "9:16", true},
		{"输出画幅设为 3 : 4。", "3:4", true},
		{"21:9 cinematic shot --ar 21:9", "21:9", true},
		{"aspect ratio: 4:3", "4:3", true},
		{"方形视频，1:1", "1:1", true},
		{"海边日落", "", true},
		{"横屏 16:9，转为 9:16", "", false},
		{"比例 2:1", "", false},
		{"画幅 1:1.5", "", false},
		{"车站的时钟显示 9:16", "", false},
		{"比分是 1:1", "", false},
		{"不要输出 16:9，保持参考图构图。", "", false},
		{"9:16:30", "", false},
	} {
		t.Run(tc.prompt, func(t *testing.T) {
			got, ok := promptRatio(tc.prompt)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.ratio, got)
		})
	}
}

func TestAdaptiveGeneration(t *testing.T) {
	image := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 512)
	ref := material{Type: "image_url", Role: "reference_image", Image: &source{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(image))}}
	clip := inlineVideo("mp42")
	for _, tc := range []struct {
		name, prompt, ratio, want string
		refs                      []material
	}{
		{"explicit prompt", "竖屏 9:16，汽车行驶", "adaptive", "9:16", nil},
		{"matching image and video", "汽车行驶", "", "9:16", []material{ref, clip}},
		{"conflicting images", "汽车行驶", "adaptive", "", []material{ref, ref}},
		{"direction conflict", "横屏视频", "adaptive", "", []material{ref}},
		{"conflicting prompt", "画幅 9:16，画幅 16:9", "", "", nil},
		{"explicit prompt overrides reference", "输出 9:16", "", "9:16", []material{ref, ref}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := bridgeForTest(t)
			s.binary = s.dir + "/test-cli"
			require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
  "auth account") data='{"userId":17,"availableCredits":"1000"}';;
  "resource upload")
    case "$*" in */0.png*) id=a;; */1.png*) id=b;; */1.mp4*) id=v;; *) exit 2;; esac
    data='{"resourceId":"'$id'"}';;
  "resource get")
    case "$*" in
      *"--resource-id a "*) data='{"image":{"width":720,"height":1280}}';;
      *"--resource-id b "*) data='{"image":{"width":1280,"height":720}}';;
      *"--resource-id v "*) data='{"video":{"width":480,"height":854}}';;
      *) exit 2;;
    esac;;
  "node create")
    echo "$@" > "$(dirname "$0")/draft"
    case "$*" in
      *"--mode t2v"*) mode=t2v; refs='[]';;
      *"--ref res:v"*) mode=m2v; refs='[{"id":"a"},{"id":"v"}]';;
      *) mode=m2v; refs='[{"id":"a"},{"id":"b"}]';;
    esac
    data='{"node":{"nodeId":"n","generation":{"model":"seedance_2.0_vip","mode":"'$mode'","durationSeconds":5,"resolution":"720p","ratio":"9:16","outputCount":1,"references":'$refs'}}}';;
  "node quote") data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}';;
  *) exit 2;;
esac
echo '{"ok":true,"data":'"$data"'}'
`), 0700))
			req := request{Model: model20, Prompt: tc.prompt, Size: "720p", Seconds: 5}
			req.Metadata.Ratio, req.Metadata.Content = tc.ratio, tc.refs
			if tc.want == "" {
				body, err := json.Marshal(req)
				require.NoError(t, err)
				require.Equal(t, http.StatusAccepted, bridgeRequest(s, "", string(body), s.key).Code)
				require.Equal(t, http.StatusOK, bridgeRequest(s, "/poll", "", s.key).Code)
				require.NoError(t, s.step())
				j, err := s.read(testID)
				require.NoError(t, err)
				assert.Equal(t, "fallback", j.Status)
				assert.Equal(t, "frame_ratio_unsupported", j.Reason)
				assert.Zero(t, j.Reserved)
				assert.NoFileExists(t, s.dir+"/draft")
				assert.Equal(t, body, bridgeRequest(s, "/claim", "", s.key).Body.Bytes())
				assert.Equal(t, http.StatusConflict, bridgeRequest(s, "/claim", "", s.key).Code)
				return
			}
			_, reason := s.prepare(&job{result: result{ID: testID}}, req)
			require.Empty(t, reason)
			args, err := os.ReadFile(s.dir + "/draft")
			require.NoError(t, err)
			assert.Contains(t, string(args), "--ratio "+tc.want)
			assert.NotContains(t, string(args), "--ratio adaptive")
		})
	}
}

func TestExplicitReferenceMode(t *testing.T) {
	const flash = "doubao-seedance-2-6-flash-261215"
	for _, tc := range []struct{ model, field, other string }{
		{flash, "omni_reference_task_type", happyWan},
		{happyWan, "reference_task_type", flash},
	} {
		t.Run(tc.model, func(t *testing.T) {
			s := bridgeForTest(t)
			body := fmt.Sprintf(`{"model":%q,"prompt":"water","size":"720p","seconds":8,"metadata":{"ratio":"9:16",%q:"reference","content":[{"role":"reference_image","type":"image_url","image_url":{"url":"https://cdn.example.org/image.png"}}]}}`, tc.model, tc.field)
			for _, invalid := range []string{
				strings.Replace(body, `"reference"`, `"edit"`, 1),
				strings.Replace(body, `"reference"`, `"extend"`, 1),
				strings.Replace(body, "reference_image", "first_frame", 1),
				strings.Replace(body, tc.model, model20, 1),
				strings.Replace(body, tc.model, tc.other, 1),
			} {
				assert.Equal(t, http.StatusBadRequest, bridgeRequest(s, "", invalid, s.key).Code)
			}
			require.Equal(t, http.StatusAccepted, bridgeRequest(s, "", body, s.key).Code)
			saved, err := s.payload(testID)
			require.NoError(t, err)
			assert.JSONEq(t, body, string(saved))
		})
	}
}

func TestReferenceVideoFormats(t *testing.T) {
	webm := append([]byte{0x1a, 0x45, 0xdf, 0xa3}, make([]byte, 1024)...)
	clip := material{Type: "video_url", Role: "reference_video", Video: &source{URL: "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(webm)}}
	// Neither official provider accepts WebM. Do not reserve a paid replay.
	_, err := sourceFile(t.Context(), clip, t.TempDir(), 0, "doubao-seedance-2-6-261215")
	require.Error(t, err)
	assert.NotErrorIs(t, err, errReferenceUnsupported)
	_, err = sourceFile(t.Context(), clip, t.TempDir(), 0, model25)
	require.NoError(t, err)
	// QuickTime brand from a MOV produced by ffmpeg. The HTTPS and inline
	// paths share the same byte check and cannot rely on a filename or MIME.
	header := "\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00qt  "
	for _, brand := range []string{header, strings.Replace(header, "qt  ", "bad!", 1)} {
		data := []byte(brand + "\x00\x00\x00\x08moov\x00\x00\x04\x08mdat" + strings.Repeat("x", 1024))
		ref := material{Type: "video_url", Role: "reference_video", Video: &source{URL: "data:video/quicktime;base64," + base64.StdEncoding.EncodeToString(data)}}
		path, err := sourceFile(t.Context(), ref, t.TempDir(), 0, model25)
		if brand != header {
			assert.Error(t, err)
			assert.NotErrorIs(t, err, errReferenceUnsupported)
			continue
		}
		require.NoError(t, err)
		assert.True(t, strings.HasSuffix(path, ".mov"))
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, data, got)
	}
}

type referenceResponse func(*http.Request) (*http.Response, error)

func (f referenceResponse) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReferenceTimeouts(t *testing.T) {
	original := mediaClient
	t.Cleanup(func() { mediaClient = original })
	synctest.Test(t, func(t *testing.T) {
		client := *original
		client.Transport = referenceResponse(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			require.True(t, ok)
			if r.URL.Path == "/video" {
				assert.Equal(t, 6*time.Minute, time.Until(deadline))
			} else {
				assert.Equal(t, 45*time.Second, time.Until(deadline))
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		mediaClient = &client
		for _, ref := range []material{
			{Type: "video_url", Role: "reference_video", Video: &source{URL: "https://cdn.example.org/video"}},
			{Type: "image_url", Role: "reference_image", Image: &source{URL: "https://cdn.example.org/image"}},
			{Type: "audio_url", Role: "reference_audio", Audio: &source{URL: "https://cdn.example.org/audio"}},
		} {
			_, err := sourceFile(t.Context(), ref, t.TempDir(), 0, model25)
			require.ErrorIs(t, err, context.DeadlineExceeded)
		}
	})
}

func inlineVideo(brand string) material {
	clip := "\x00\x00\x00\x14ftyp" + brand + "\x00\x00\x00\x00isom\x00\x00\x00\x08moov\x00\x00\x04\x08mdat" + strings.Repeat("x", 1024)
	return material{Type: "video_url", Role: "reference_video", Video: &source{URL: "data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte(clip))}}
}

func TestLoginFailureChecksReferencesBeforeReplay(t *testing.T) {
	_, err := sourceFile(t.Context(), inlineVideo("iso5"), t.TempDir(), 0, model20)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errReferenceUnsupported)
	for _, tc := range []struct {
		name, status, reason string
		refs                 []material
	}{
		{"text", "fallback", "login_unavailable", nil},
		{"private", "failed", "invalid_media", []material{{Type: "video_url", Role: "reference_video", Video: &source{URL: "https://127.0.0.1/clip.mp4"}}}},
		{"inline", "failed", "login_unavailable", []material{inlineVideo("mp42")}},
		{"inline-iso", "failed", "invalid_media", []material{inlineVideo("iso5")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := bridgeForTest(t)
			s.binary = s.dir + "/missing-cli"
			var req request
			require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
			req.Metadata.Content = tc.refs
			body, err := json.Marshal(req)
			require.NoError(t, err)
			require.Equal(t, 202, bridgeRequest(s, "", string(body), s.key).Code)
			require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
			require.NoError(t, s.step())
			j, err := s.read(testID)
			require.NoError(t, err)
			assert.Equal(t, tc.status, j.Status)
			assert.Equal(t, tc.reason, j.Reason)
			if tc.status == "fallback" {
				assert.Equal(t, 200, bridgeRequest(s, "/claim", "", s.key).Code)
			}
			assert.Equal(t, 409, bridgeRequest(s, "/claim", "", s.key).Code)
			assert.NoFileExists(t, s.path(testID, ".sealed"))
		})
	}
}

func TestOfficialReferenceReplay(t *testing.T) {
	private := material{Type: "video_url", Role: "reference_video", Video: &source{URL: "https://127.0.0.1/clip.mp4"}}
	_, err := sourceFile(t.Context(), private, t.TempDir(), 0, model20)
	require.ErrorContains(t, err, "private reference address")
	assert.NotErrorIs(t, err, errReferenceUnsupported)

	// Keep the large input sparse. The bridge must enforce the actual byte
	// count even when the public HTTPS server sends no Content-Length.
	dir := t.TempDir()
	writeClip := func(name, brand string, size int64) {
		t.Helper()
		f, err := os.Create(dir + "/" + name)
		require.NoError(t, err)
		_, err = f.WriteString("\x00\x00\x00\x14ftyp" + brand + "\x00\x00\x00\x00isom\x00\x00\x00\x08moov")
		require.NoError(t, err)
		require.NoError(t, binary.Write(f, binary.BigEndian, uint32(size-28)))
		_, err = f.WriteString("mdat")
		require.NoError(t, err)
		require.NoError(t, f.Truncate(size))
		require.NoError(t, f.Close())
	}
	writeClip("large", "mp42", 60<<20)
	writeClip("movie", "qt  ", 51<<20)
	writeClip("oversized", "mp42", (200<<20)+1)
	writeClip("iso", "iso5", 4096)
	writeClip("avc", "avc1", 4096)
	writeClip("dash", "dash", 4096)
	writeClip("padded", "iso5", 4096)
	require.NoError(t, os.Truncate(dir+"/padded", 4099))
	writeClip("to-eof", "iso5", 4096)
	f, err := os.OpenFile(dir+"/to-eof", os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = f.WriteAt(make([]byte, 4), 28)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	assert.False(t, validMP4(dir+"/padded"))
	assert.False(t, validMP4(dir+"/to-eof"))
	writeClip("broken", "iso5", 4096)
	require.NoError(t, os.Truncate(dir+"/broken", 2048))
	writeClip("truncated", "mp42", 4096)
	require.NoError(t, os.Truncate(dir+"/truncated", 2048))
	require.NoError(t, os.WriteFile(dir+"/webm", append([]byte{0x1a, 0x45, 0xdf, 0xa3}, make([]byte, 1024)...), 0600))
	images := map[string]string{
		"gif":       "GIF89a\x90\x01\x90\x01\x00\x00\x00\x2c",
		"bmp":       "BM\x00\x04\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00\x10\x00\x00\x00\x14\x00\x00\x00\x01\x00\x18\x00",
		"tiff":      "II\x2a\x00\x08\x00\x00\x00\x01\x00",
		"heic":      "\x00\x00\x00\x14ftypheic\x00\x00\x00\x00mif1\x00\x00\x00\x20meta",
		"fake-heic": "\x00\x00\x00\x14ftypheic\x00\x00\x00\x00mif1",
		"fake-gif":  "GIF89a\x90\x01\x90\x01\x00\x00\x00",
		"fake":      "BMthis is not a bitmap",
		"bad":       "not an image",
	}
	original := mediaClient
	t.Cleanup(func() { mediaClient = original })
	mediaClient = &http.Client{Transport: referenceResponse(func(r *http.Request) (*http.Response, error) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		resp := &http.Response{StatusCode: http.StatusOK, ContentLength: -1}
		if header, ok := images[name]; ok {
			resp.Body = io.NopCloser(strings.NewReader(header + strings.Repeat("\x00", 1024-len(header))))
		} else if name == "denied" {
			resp.StatusCode, resp.Body = 403, http.NoBody
		} else {
			f, err := os.Open(dir + r.URL.Path)
			if err != nil {
				return nil, err
			}
			resp.Body = f
		}
		return resp, nil
	})}
	t.Run("login unavailable", func(t *testing.T) {
		s := bridgeForTest(t)
		s.binary = s.dir + "/missing-cli"
		for _, tc := range []struct{ name, status, reason string }{
			{"denied", "failed", "invalid_media"},
			{"truncated", "failed", "invalid_media"},
			{"webm", "failed", "login_unavailable"},
			{"iso", "fallback", "login_unavailable"},
		} {
			var req request
			require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
			req.Metadata.Content = []material{{Type: "video_url", Role: "reference_video", Video: &source{URL: "https://cdn.example.org/" + tc.name}}}
			b, err := json.Marshal(req)
			require.NoError(t, err)
			j, err := s.enqueue(testID+tc.name, b, req)
			require.NoError(t, err)
			s.start(&j, 0)
			assert.Equal(t, tc.status, j.Status, tc.name)
			assert.Equal(t, tc.reason, j.Reason, tc.name)
		}
	})
	for _, tc := range []struct {
		model, file string
		fallback    bool
	}{
		{"doubao-seedance-2-0-fast-260128", "large", true},
		{"doubao-seedance-2-0-mini-260615", "large", true},
		{model20, "large", true},
		{model20, "movie", true},
		{model20, "oversized", false},
		{happyWan, "iso", true},
		{model25, "avc", true},
		{model25, "dash", true},
		{model20, "padded", true},
		{model20, "to-eof", true},
		{model25, "gif", true},
		{happyWan, "bmp", true},
		{model20, "tiff", true},
		{"doubao-seedance-2-6-261215", "heic", true},
		{model20, "bad", false},
		{happyWan, "fake", false},
		{model20, "fake-heic", false},
		{model20, "fake-gif", false},
		{happyWan, "broken", false},
		{model20, "denied", false},
		{model25, "gif+denied", false},
	} {
		t.Run(tc.model+"/"+tc.file, func(t *testing.T) {
			s := bridgeForTest(t)
			s.binary = s.dir + "/test-cli"
			require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
echo "$1 $2" >> "$(dirname "$0")/calls"
echo '{"ok":true,"data":{"userId":17}}'
`), 0700))
			var req request
			require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
			req.Model = tc.model
			for _, name := range strings.Split(tc.file, "+") {
				ref := &source{URL: "https://cdn.example.org/" + name}
				m := material{Type: "video_url", Role: "reference_video", Video: ref}
				if _, ok := images[name]; ok {
					m = material{Type: "image_url", Role: "reference_image", Image: ref}
				}
				req.Metadata.Content = append(req.Metadata.Content, m)
			}
			b, err := json.Marshal(req)
			require.NoError(t, err)
			require.Equal(t, 202, bridgeRequest(s, "", string(b), s.key).Code)
			require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
			require.NoError(t, s.step())
			j, err := s.read(testID)
			require.NoError(t, err)
			assert.Zero(t, j.Reserved)
			calls, err := os.ReadFile(s.dir + "/calls")
			require.NoError(t, err)
			assert.Equal(t, "auth account\n", string(calls))
			if tc.fallback {
				require.Equal(t, "fallback", j.Status, j.Reason)
				assert.Equal(t, "reference_unsupported", j.Reason)
				reply := bridgeRequest(s, "/claim", "", s.key)
				require.Equal(t, 200, reply.Code)
				assert.Equal(t, b, reply.Body.Bytes())
			} else {
				assert.Equal(t, "failed", j.Status)
				assert.Equal(t, "invalid_media", j.Reason)
			}
			assert.Equal(t, 409, bridgeRequest(s, "/claim", "", s.key).Code)
		})
	}
}

func TestInlineVideoCannotReplayAfterRestart(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
  "auth account") data='{"userId":17,"availableCredits":"1000"}';;
  "resource upload") data='{"resourceId":"ref"}';;
  "node create") data='{"node":{"nodeId":"n","generation":{"model":"seedance_2.0_vip","mode":"m2v","durationSeconds":5,"ratio":"16:9","resolution":"720p","outputCount":1,"references":[{"id":"ref"}]}}}';;
  "node quote") data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}';;
  "node confirm") data='{"creditCeiling":30,"creditConfirmationToken":"private"}';;
  "node run") data='{}';;
  "operation status") data='{"state":"failed","resources":[{"state":"failed","serviceCode":503}]}';;
  *) exit 2;;
esac
echo '{"ok":true,"data":'"$data"'}'
`), 0700))
	var req request
	require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
	req.Metadata.Content = []material{inlineVideo("mp42")}
	b, err := json.Marshal(req)
	require.NoError(t, err)
	require.Equal(t, 202, bridgeRequest(s, "", string(b), s.key).Code)
	require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
	require.NoError(t, s.step())
	j, err := s.read(testID)
	require.NoError(t, err)
	require.Equal(t, "running", j.Status, j.Reason)
	restart, err := newServer(t.Context(), s.dir, s.key)
	require.NoError(t, err)
	restart.binary, restart.owner, restart.project = s.binary, s.owner, s.project
	require.NoError(t, restart.step())
	j, err = restart.read(testID)
	require.NoError(t, err)
	assert.Equal(t, "technical_failure", j.Reason)
	assert.Equal(t, "failed", j.Status)
	assert.Equal(t, 409, bridgeRequest(restart, "/claim", "", s.key).Code)
	assert.NoFileExists(t, s.path(testID, ".sealed"))
}

func TestGenerationConcurrency(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
  "operation status") data='{"state":"running"}';;
  "auth account") data='{"userId":17,"availableCredits":"1000"}';;
  "node create") data='{"node":{"nodeId":"n","generation":{"model":"seedance_2.0_vip","mode":"t2v","durationSeconds":5,"ratio":"16:9","resolution":"720p","outputCount":1}}}';;
  "node quote") data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}';;
  "node confirm") data='{"creditCeiling":30,"creditConfirmationToken":"private"}';;
  "node run") echo run >> "$(dirname "$0")/runs"; data='{}';;
  *) exit 1;;
esac
echo '{"ok":true,"data":'"$data"'}'
`), 0700))
	for i := range 9 {
		id := fmt.Sprintf("%s%d", testID, i)
		require.NoError(t, s.save(job{result: result{ID: id, Status: "running"}, ChannelID: 39, Submit: id, Created: time.Now().Unix()}))
	}
	require.Equal(t, 202, bridgeRequest(s, "", testPayload, s.key).Code)
	poll := func(channel, limit string) int {
		r := httptest.NewRequest("POST", "/jobs/"+testID+"/poll", nil)
		r.Header.Set("Authorization", "Bearer "+s.key)
		r.Header.Set("X-Jimeng-Channel-ID", channel)
		r.Header.Set("X-Jimeng-Max-In-Flight", limit)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	for _, value := range []string{"", "0", "-1", "101", "many"} {
		require.Equal(t, 400, poll("39", value), value)
	}
	require.Equal(t, 400, poll("", "10"))
	require.Equal(t, 200, poll("39", "9"))
	require.Equal(t, 409, poll("40", "10"))
	require.NoError(t, s.step())
	tenth, err := s.read(testID)
	require.NoError(t, err)
	require.Equal(t, "queued", tenth.Status)
	require.Equal(t, 200, poll("39", "10"))
	require.NoError(t, s.step())
	tenth, err = s.read(testID)
	require.NoError(t, err)
	require.Equal(t, "running", tenth.Status)
	require.NotEmpty(t, tenth.Submit)

	waiting := testID + "next"
	_, err = s.enqueue(waiting, []byte(testPayload), request{})
	require.NoError(t, err)
	_, err = s.activate(waiting, 39, 10)
	require.NoError(t, err)
	require.NoError(t, s.step())
	j, err := s.read(waiting)
	require.NoError(t, err)
	require.Equal(t, "queued", j.Status)

	// Drain in place without cancelling or replaying existing submissions.
	require.Equal(t, 200, poll("39", "2"))
	for i := range 8 {
		finished, err := s.read(fmt.Sprintf("%s%d", testID, i))
		require.NoError(t, err)
		finished.finish("succeeded", "")
		require.NoError(t, s.save(finished))
	}
	require.NoError(t, s.step())
	restart, err := newServer(t.Context(), s.dir, s.key)
	require.NoError(t, err)
	restart.binary, restart.owner, restart.project = s.binary, s.owner, s.project
	s = restart
	require.NoError(t, s.step())
	require.Equal(t, 200, poll("39", "2"))
	require.NoError(t, s.step())
	j, err = s.read(waiting)
	require.NoError(t, err)
	assert.Equal(t, "queued", j.Status)
	j, err = s.read(testID)
	require.NoError(t, err)
	assert.Equal(t, "running", j.Status)
	assert.Equal(t, tenth.Submit, j.Submit)
	runs, err := os.ReadFile(s.dir + "/runs")
	require.NoError(t, err)
	assert.Equal(t, "run\n", string(runs))

	other := testID + "other"
	_, err = s.enqueue(other, []byte(testPayload), request{})
	require.NoError(t, err)
	_, err = s.activate(other, 40, 1)
	require.NoError(t, err)
	require.NoError(t, s.step())
	j, err = s.read(other)
	require.NoError(t, err)
	assert.Equal(t, "running", j.Status)

	last, err := s.read(testID + "8")
	require.NoError(t, err)
	last.finish("succeeded", "")
	require.NoError(t, s.save(last))
	require.NoError(t, s.step())
	j, err = s.read(waiting)
	require.NoError(t, err)
	assert.Equal(t, "running", j.Status)
}

func TestReadinessWhileDrainingAfterConcurrencyCut(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
[ "$1 $2 $3" = "operation status healthy" ] || exit 1
echo '{"ok":true,"data":{"state":"running"}}'
`), 0700))
	for _, submit := range []string{"missing", "healthy"} {
		require.NoError(t, s.save(job{
			result:    result{ID: testID + submit, Status: "running"},
			ChannelID: 39, Submit: submit, Created: time.Now().Unix(),
		}))
	}
	for _, limit := range []int{2, 1} {
		_, err := s.activate(testID+"missing", 39, limit)
		require.NoError(t, err)
		require.NoError(t, s.step())
		assert.False(t, s.blocked.Load(), "a healthy job is still running at limit %d", limit)
	}
	j, err := s.read(testID + "healthy")
	require.NoError(t, err)
	j.finish("succeeded", "")
	require.NoError(t, s.save(j))
	require.NoError(t, s.step())
	assert.True(t, s.blocked.Load(), "the only remaining slot is stalled")
}

func TestInconclusiveJobsReleaseSlotsAfterRestart(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2 $3" in
  "operation status missing") exit 1;;
  "operation status done") echo '{"ok":true,"data":{"state":"succeeded","resources":[{"resourceId":"r","state":"succeeded"}]}}';;
  "resource get "*) echo '{"ok":true,"data":{"status":"success","creditsAmount":9}}';;
  "resource download "*) exit 1;;
  "auth account "*) echo '{"ok":true,"data":{"userId":19}}';;
  *) echo unexpected >> "$(dirname "$0")/unexpected"; exit 1;;
esac
`), 0700))
	ready := func() int {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/ready", nil))
		return w.Code
	}
	ids := []string{testID + "a", testID + "b"}
	for i, id := range ids {
		require.NoError(t, s.save(job{result: result{ID: id, Status: "running"}, Submit: []string{"missing", "done"}[i],
			Created: time.Now().Unix(), Day: today(), Reserved: 10}))
	}
	require.NoError(t, s.step())
	assert.Equal(t, 503, ready())
	require.Equal(t, 202, bridgeRequest(s, "", testPayload, s.key).Code)
	require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
	for _, id := range ids {
		j, err := s.read(id)
		require.NoError(t, err)
		require.Equal(t, "running", j.Status)
		// Advance only the persisted observation clock.
		j.UnconfirmedSince = time.Now().Add(-16 * time.Minute).Unix()
		require.NoError(t, s.save(j))
	}
	restarted, err := newServer(t.Context(), s.dir, s.key)
	require.NoError(t, err)
	restarted.binary, restarted.owner = s.binary, s.owner
	s = restarted
	require.NoError(t, s.step())
	// A long outage followed by a single unsuccessful poll is not 15
	// minutes of continuous online observation. The queued job still waits.
	assert.Equal(t, 503, ready())
	waiting, err := s.read(testID)
	require.NoError(t, err)
	require.Equal(t, "queued", waiting.Status)
	for _, id := range ids {
		j, err := s.read(id)
		require.NoError(t, err)
		require.Equal(t, "running", j.Status)
		j.UnconfirmedSince = time.Now().Add(-16 * time.Minute).Unix()
		require.NoError(t, s.save(j))
	}
	require.NoError(t, s.step())
	assert.Equal(t, 204, ready())
	queued, err := s.read(testID)
	require.NoError(t, err)
	assert.Equal(t, "owner_mismatch", queued.Reason, "new work can proceed, but an unexpected account cannot generate")
	assert.Equal(t, "failed", queued.Status)
	for i, id := range ids {
		j, err := s.read(id)
		require.NoError(t, err)
		assert.Equal(t, "failed", j.Status)
		assert.Equal(t, []string{"submission_unconfirmed", "download_failed"}[i], j.Reason)
		assert.Equal(t, int64(10), j.Reserved)
		assert.NotEmpty(t, j.Submit)
		if i == 1 {
			require.NotNil(t, j.Spent)
			assert.Equal(t, int64(9), *j.Spent)
		}
	}
	assert.NoFileExists(t, s.dir+"/unexpected")
}

func TestResourceCancellationAndAbsoluteDeadline(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$3" in
  expired) exit 1;;
  *) echo '{"ok":true,"data":{"state":"'"$3"'","resources":[{"state":"canceled","serviceCode":503}]}}';;
esac
`), 0700))
	for _, state := range []string{"partial_failed", "failed", "expired"} {
		j := job{result: result{ID: testID + state, Status: "running"}, Submit: state, Started: time.Now().Unix()}
		if state == "expired" {
			j.Started = time.Now().Add(-25 * time.Hour).Unix()
		}
		require.NoError(t, s.save(j))
	}
	require.NoError(t, s.step())
	for state, reason := range map[string]string{"partial_failed": "cancelled", "failed": "cancelled", "expired": "submission_unconfirmed"} {
		j, err := s.read(testID + state)
		require.NoError(t, err)
		assert.Equal(t, "failed", j.Status, state)
		assert.Equal(t, reason, j.Reason, state)
	}
}

func TestDraftFailuresBeforeGeneration(t *testing.T) {
	for _, tc := range []struct {
		code, status, reason string
		attempts             int
	}{
		{"503", "fallback", "technical_failure", 2},
		{"40005", "fallback", "technical_failure", 2},
		{"40006", "fallback", "technical_failure", 2},
		{"40008", "fallback", "technical_failure", 2},
		{"40007", "failed", "draft_failed", 1},
		{"40001", "failed", "draft_failed", 1},
		{"403", "failed", "draft_failed", 1},
	} {
		t.Run(tc.code, func(t *testing.T) {
			s := bridgeForTest(t)
			s.binary = s.dir + "/test-cli"
			cli := `#!/bin/sh
shift 3
case "$1 $2" in
  "auth account") echo '{"ok":true,"data":{"userId":17,"availableCredits":"1000"}}';;
  "node create") echo "$@" >> "$(dirname "$0")/drafts"; echo '{"ok":false,"error":{"code":` + tc.code + `}}'; exit 1;;
  *) echo unexpected >> "$(dirname "$0")/unexpected"; exit 1;;
esac
`
			require.NoError(t, os.WriteFile(s.binary, []byte(cli), 0700))
			require.Equal(t, 202, bridgeRequest(s, "", testPayload, s.key).Code)
			require.Equal(t, 200, bridgeRequest(s, "/poll", "", s.key).Code)
			require.NoError(t, s.step())
			j, err := s.read(testID)
			require.NoError(t, err)
			assert.Equal(t, tc.status, j.Status)
			assert.Equal(t, tc.reason, j.Reason)
			log, err := os.ReadFile(s.dir + "/drafts")
			require.NoError(t, err)
			attempts := strings.Split(strings.TrimSpace(string(log)), "\n")
			require.Len(t, attempts, tc.attempts)
			assert.Equal(t, attempts[0], attempts[len(attempts)-1])
			assert.Contains(t, attempts[0], "--update-id")
			assert.NoFileExists(t, s.dir+"/unexpected")
		})
	}
}

func TestConfirmationOutageDoesNotRunNode(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
echo "$1 $2" >> "$(dirname "$0")/attempts"
echo '{"ok":false,"error":{"code":40008}}'
exit 1
`), 0700))
	j := job{result: result{ID: testID}, Node: "n", Reserved: 30}
	s.run(&j)
	assert.Equal(t, "fallback", j.Status)
	assert.Equal(t, "technical_failure", j.Reason)
	assert.Zero(t, j.Reserved)
	calls, err := os.ReadFile(s.dir + "/attempts")
	require.NoError(t, err)
	assert.Equal(t, "node confirm\nnode confirm\n", string(calls))
}

func TestUploadRetriesPreserveIdentityAndTLSFailureStops(t *testing.T) {
	s := bridgeForTest(t)
	s.binary = s.dir + "/test-cli"
	require.NoError(t, os.WriteFile(s.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
  "auth account")
    if [ -f "$(dirname "$0")/tls" ]; then
      echo '{"ok":false,"error":{"code":40007}}'
      exit 1
    fi
    echo '{"ok":true,"data":{"userId":17}}';;
  "resource upload")
    echo "$@" >> "$(dirname "$0")/uploads"
    echo '{"ok":false,"error":{"code":40005}}'
    exit 1;;
  *) exit 2;;
esac
`), 0700))
	var req request
	require.NoError(t, json.Unmarshal([]byte(testPayload), &req))
	image := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 512)
	req.Metadata.Content = []material{{Type: "image_url", Role: "reference_image",
		Image: &source{URL: "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(image))}}}
	j := job{result: result{ID: testID}}
	_, reason := s.prepare(&j, req)
	assert.Equal(t, "technical_failure", reason)
	require.NoError(t, os.WriteFile(s.dir+"/tls", nil, 0600))
	_, reason = s.prepare(&j, req)
	assert.Equal(t, "connection_verification_failed", reason)
	calls, err := os.ReadFile(s.dir + "/uploads")
	require.NoError(t, err)
	attempts := strings.Split(strings.TrimSpace(string(calls)), "\n")
	require.Len(t, attempts, 2)
	assert.Contains(t, attempts[0], "--resource-id")
	assert.Equal(t, attempts[0], attempts[1])
}

func TestVideoAudioAfterRestart(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("media integration requires ffmpeg")
	}
	original := t.TempDir() + "/original.mp4"
	cmd := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=5:d=5",
		"-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono:d=5", "-c:v", "mpeg4", "-c:a", "aac", original)
	require.NoError(t, cmd.Run())
	raw, err := os.ReadFile(original)
	require.NoError(t, err)
	streams := func(path string) []string {
		t.Helper()
		out, err := exec.Command(ffmpeg, "-v", "error", "-i", path, "-map", "0:v", "-map", "0:a?", "-c", "copy", "-f", "streamhash", "-").Output()
		require.NoError(t, err)
		// FFmpeg 9 adds comment headers to streamhash.
		return slices.DeleteFunc(strings.Split(strings.TrimSpace(string(out)), "\n"), func(line string) bool {
			return strings.HasPrefix(line, "#")
		})
	}
	hashes := streams(original)
	require.Len(t, hashes, 2)
	for _, tc := range []struct {
		name, audio, frame, failure string
	}{
		{"silent", "false", "", ""}, {"with sound", "true", "", ""}, {"default", "", "", ""},
		{"remux failure", "false", "", "audio_removal_failed"},
		{"muted Seedance frame", "false", "png", ""}, {"HappyWan frame", "", "jpeg", ""},
		{"frame failure", "", "png", "last_frame_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := bridgeForTest(t)
			body := testPayload
			if tc.audio != "" {
				body = strings.Replace(body, `"ratio":`, `"generate_audio":`+tc.audio+`,"ratio":`, 1)
			}
			if tc.frame != "" {
				body = strings.Replace(body, `"ratio":`, `"return_last_frame":true,"watermark":false,"ratio":`, 1)
				if tc.frame == "jpeg" {
					body = strings.Replace(body, model20, happyWan, 1)
				}
			}
			require.Equal(t, 202, bridgeRequest(s, "", body, s.key).Code)
			j, err := s.read(testID)
			require.NoError(t, err)
			j.Status, j.Submit, j.Reserved = "running", "original-submit", 20
			require.NoError(t, s.save(j))
			restarted, err := newServer(t.Context(), s.dir, s.key)
			require.NoError(t, err)
			restarted.binary = s.dir + "/test-cli"
			require.NoError(t, os.WriteFile(s.dir+"/original.mp4", raw, 0600))
			require.NoError(t, os.WriteFile(restarted.binary, []byte(`#!/bin/sh
shift 3
case "$1 $2" in
 "operation status") echo '{"ok":true,"data":{"state":"succeeded","resources":[{"state":"succeeded","resourceId":"r"}]}}';;
 "resource get") echo '{"ok":true,"data":{"status":"success","creditsAmount":18}}';;
 "resource download") cp "$(dirname "$0")/original.mp4" "$7" && echo '{"ok":true}';;
 *) exit 1;;
esac
`), 0700))
			if tc.failure != "" {
				require.NoError(t, os.WriteFile(s.dir+"/ffmpeg", []byte("#!/bin/sh\nexit 1\n"), 0700))
				t.Setenv("PATH", s.dir+":"+os.Getenv("PATH"))
			}
			require.NoError(t, restarted.step())
			j, err = restarted.read(testID)
			require.NoError(t, err)
			require.NotNil(t, j.Spent)
			assert.Equal(t, int64(18), *j.Spent)
			assert.Equal(t, 409, bridgeRequest(restarted, "/claim", "", s.key).Code)
			assert.NoFileExists(t, s.path(testID, ".partial.mp4"))
			assert.NoFileExists(t, s.path(testID, ".muted.mp4"))
			getFrame := func(method, key string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, "/jobs/"+testID+"/last_frame", nil)
				req.Header.Set("Authorization", "Bearer "+key)
				w := httptest.NewRecorder()
				restarted.ServeHTTP(w, req)
				return w
			}
			if tc.failure != "" {
				assert.Equal(t, "failed", j.Status)
				assert.Equal(t, tc.failure, j.Reason)
				assert.NoFileExists(t, s.path(testID, ".mp4"))
				assert.NoFileExists(t, s.path(testID, ".frame"))
				assert.Equal(t, 409, getFrame("GET", s.key).Code)
				return
			}
			require.Equal(t, "succeeded", j.Status, j.Reason)
			path := s.path(testID, ".mp4")
			if tc.audio == "false" {
				assert.Equal(t, hashes[:1], streams(path), "exact video packets, no audio")
			} else {
				b, err := os.ReadFile(path)
				require.NoError(t, err)
				assert.Equal(t, raw, b)
			}
			if tc.frame == "" {
				assert.Equal(t, 409, getFrame("GET", s.key).Code)
				return
			}
			assert.Equal(t, 401, getFrame("GET", "bad").Code)
			assert.Equal(t, 200, getFrame("HEAD", s.key).Code)
			frame := getFrame("GET", s.key)
			require.Equal(t, 200, frame.Code)
			assert.Equal(t, "image/"+tc.frame, frame.Header().Get("Content-Type"))
			assert.Equal(t, frame.Body.Bytes(), getFrame("GET", s.key).Body.Bytes())
			// Decode from the beginning to independently locate the final presentation frame.
			codec := "png"
			if tc.frame == "jpeg" {
				codec = "mjpeg"
			}
			last, err := exec.Command(ffmpeg, "-v", "error", "-i", original, "-vf", "select=eq(n\\,24)",
				"-frames:v", "1", "-c:v", codec, "-threads", "1", "-q:v", "2", "-f", "image2pipe", "-").Output()
			require.NoError(t, err)
			assert.Equal(t, last, frame.Body.Bytes())
			j.Ended = time.Now().Add(-25 * time.Hour).Unix()
			require.NoError(t, restarted.save(j))
			require.NoError(t, restarted.step())
			assert.NoFileExists(t, s.path(testID, ".frame"))
		})
	}
}

func TestDownloadRequiresCompleteMedia(t *testing.T) {
	path := t.TempDir() + "/video.mp4"
	complete := []byte("\x00\x00\x00\x0cftypisom\x00\x00\x00\x0cmoovtest\x00\x00\x08\x08mdat" + strings.Repeat("x", 2048))
	require.NoError(t, os.WriteFile(path, complete, 0600))
	assert.True(t, validMP4(path))
	require.NoError(t, os.Truncate(path, int64(len(complete)-1)))
	assert.False(t, validMP4(path))
}
