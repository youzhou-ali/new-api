package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"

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
 "node quote") data='{"consumptionSubject":{"kind":"personal","userId":"17"},"confirmable":true,"totalMaxCredits":30,"items":[{"nodeId":"n","maxCredits":30}]}';;
 "node confirm") data='{"creditCeiling":30,"creditConfirmationToken":"private"}';;
 "node run") echo run >> "$(dirname "$0")/runs"; exit 1;;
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
	_, err = s.activate(secondID)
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
	for _, code := range []int{0, 20057, 401, 403, -1, 500, 502, 503, 504} {
		j := job{}
		j.reject(code)
		assert.Equal(t, code >= 500 && code <= 504, j.Status == "fallback")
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
