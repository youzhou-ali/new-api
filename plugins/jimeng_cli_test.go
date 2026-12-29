package plugins_test

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJimengCLIVideoOptions(t *testing.T) {
	source, err := builtinplugins.Source("jimeng-cli")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().RegisterFactory(source, jsplugin.Options{Key: "jimeng-cli"})
	require.NoError(t, err)
	const seed20 = "doubao-seedance-2-0-260128"
	const flash = "doubao-seedance-2-6-flash-261215"
	const video = `[{"type":"video_url","role":"reference_video","video_url":{"url":"https://cdn.example.org/clip.mp4"}}]`
	const reference = `"omni_reference_task_type":"reference","ratio":"9:16","content":` + video
	const wanReference = `"reference_task_type":"reference","ratio":"9:16","content":` + video
	const first = `{"type":"image_url","role":"first_frame","image_url":{"url":"https://cdn.example.org/start.png"}}`
	const last = `{"type":"image_url","role":"last_frame","image_url":{"url":"https://cdn.example.org/end.png"}}`
	for _, tc := range []struct {
		name, model, options, want string
	}{
		{"expiry at minimum", seed20, `{"ratio":"16:9","execution_expires_after":3600}`,
			`{"size":"720p","metadata":{"ratio":"16:9","execution_expires_after":3600}}`},
		{"expiry on first frame", flash, `{"input_reference":"https://cdn.example.org/start.png","metadata":{"execution_expires_after":259200}}`,
			`{"size":"720p","metadata":{"content":[` + first + `],"execution_expires_after":259200}}`},
		{"expiry in JSON metadata_json", flash, `{"ratio":"16:9","metadata_json":{"execution_expires_after":7200}}`, ""},
		{"top-level expiry with JSON metadata_json", flash, `{"ratio":"16:9","execution_expires_after":3600,"metadata_json":{"generate_audio":false}}`, ""},
		{"expiry below minimum", flash, `{"ratio":"16:9","execution_expires_after":3599}`, ""},
		{"expiry above maximum", flash, `{"ratio":"16:9","execution_expires_after":259201}`, ""},
		{"fractional expiry", flash, `{"ratio":"16:9","execution_expires_after":3600.5}`, ""},
		{"string expiry", flash, `{"ratio":"16:9","execution_expires_after":"3600"}`, ""},
		{"boolean expiry", flash, `{"ratio":"16:9","execution_expires_after":true}`, ""},
		{"null expiry", flash, `{"ratio":"16:9","execution_expires_after":null}`, ""},
		{"duplicate expiry", flash, `{"ratio":"16:9","execution_expires_after":3600,"metadata":{"execution_expires_after":7200}}`, ""},
		{"HappyWan expiry", "happywan", `{"ratio":"16:9","metadata":{"execution_expires_after":3600}}`, ""},
		{"portrait", flash, `{"size":"1080X1920","seed":-1,"draft":false,"return_last_frame":false}`,
			`{"size":"1080p","metadata":{"ratio":"9:16"}}`},
		{"low resolution", seed20, `{"size":"864x496","resolution":"480p"}`,
			`{"size":"480p","metadata":{"ratio":"16:9"}}`},
		{"square 4k", seed20, `{"size":"2880x2880","ratio":"1:1"}`,
			`{"size":"4k","metadata":{"ratio":"1:1"}}`},
		{"nested defaults", "happywan", `{"size":"1280*720","metadata":{"parameters":{"reference_task_type":"auto","audio":false,"return_last_frame":true,"watermark":false}}}`,
			`{"size":"720p","metadata":{"ratio":"16:9","generate_audio":false,"return_last_frame":true,"watermark":false}}`},
		{"HappyWan reference", "happywan", `{` + wanReference + `}`, `{"size":"1080p","metadata":{` + wanReference + `}}`},
		{"HappyWan nested reference", "happywan", `{"metadata":{"parameters":{"reference_task_type":"reference","ratio":"9:16"},"content":` + video + `}}`,
			`{"size":"1080p","metadata":{` + wanReference + `}}`},
		{"HappyWan adaptive frames", "happywan", `{"metadata":{"reference_task_type":"auto","ratio":"adaptive","content":[` + first + "," + last + `]}}`,
			`{"size":"1080p","metadata":{"ratio":"adaptive","content":[` + first + "," + last + `]}}`},
		{"HappyWan reference without material", "happywan", `{"ratio":"9:16","reference_task_type":"reference"}`, ""},
		{"HappyWan reference on frames", "happywan", `{"ratio":"9:16","reference_task_type":"reference","content":[` + first + "," + last + `]}`, ""},
		{"HappyWan adaptive reference", "happywan", `{"ratio":"adaptive","reference_task_type":"reference","content":` + video + `}`,
			`{"size":"1080p","metadata":{"ratio":"adaptive","reference_task_type":"reference","content":` + video + `}}`},
		{"HappyWan omitted ratio", "happywan", `{"prompt":"画幅 9:16，water"}`, `{"size":"1080p","metadata":{}}`},
		{"HappyWan duplicate mode", "happywan", `{"parameters":{"reference_task_type":"auto"},` + wanReference + `}`, ""},
		{"HappyWan mixed modes", "happywan", `{"omni_reference_task_type":"reference",` + wanReference + `}`, ""},
		{"HappyWan mode on Seedance", flash, `{` + wanReference + `}`, ""},
		{"HappyWan edit", "happywan", `{"ratio":"9:16","reference_task_type":"edit","content":` + video + `}`, ""},
		{"HappyWan extend", "happywan", `{"ratio":"9:16","reference_task_type":"extend","content":` + video + `}`, ""},
		{"explicit reference", "doubao-seedance-2-5-260628", `{` + reference + `}`, `{"size":"720p","metadata":{` + reference + `}}`},
		{"duplicate task type", flash, `{"omni_reference_task_type":"edit","metadata":{` + reference + `}}`, ""},
		{"reference without material", flash, `{"ratio":"9:16","omni_reference_task_type":"reference"}`, ""},
		{"reference on first frame", flash, `{"ratio":"9:16","input_reference":"https://cdn.example.org/frame.png","omni_reference_task_type":"reference"}`, ""},
		{"legacy Seedance", seed20, `{` + reference + `}`, ""},
		{"other provider", "happywan", `{` + reference + `}`, ""},
		{"edit is not reference", flash, `{"ratio":"9:16","omni_reference_task_type":"edit","content":` + video + `}`, ""},
		{"extend is not reference", flash, `{"ratio":"9:16","omni_reference_task_type":"extend","content":` + video + `}`, ""},
		{"fixed seed", seed20, `{"ratio":"16:9","seed":0}`, ""},
		{"nested fixed seed", flash, `{"ratio":"16:9","metadata":{"seed":53}}`, ""},
		{"sample", seed20, `{"ratio":"16:9","draft":true}`, ""},
		{"visible watermark", flash, `{"ratio":"16:9","watermark":true}`, ""},
		{"untyped flag", flash, `{"ratio":"16:9","return_last_frame":"false"}`, ""},
		{"audio conflict", "happywan", `{"ratio":"16:9","audio":true,"metadata":{"generate_audio":false}}`, ""},
		{"ambiguous size", seed20, `{"size":"1280x720","ratio":"9:16"}`, ""},
		{"nonstandard size", seed20, `{"size":"1234x768","ratio":"16:9"}`, ""},
		{"unavailable 4k", flash, `{"size":"3840x2160"}`, ""},
		{"unspecified framing", flash, `{"size":"720p"}`, ""},
		{"adaptive first frame", seed20, `{"ratio":"adaptive","input_reference":"https://cdn.example.org/start.png"}`,
			`{"size":"720p","metadata":{"ratio":"adaptive","content":[` + first + `]}}`},
		{"adaptive frame pair", flash, `{"size":"720p","metadata":{"ratio":"adaptive","content":[` + first + "," + last + `]}}`,
			`{"size":"720p","metadata":{"ratio":"adaptive","content":[` + first + "," + last + `]}}`},
		{"adaptive text", flash, `{"ratio":"adaptive"}`, ""},
		{"adaptive text with ratio in prompt", flash, `{"prompt":"竖屏 9：16，water","ratio":"adaptive"}`,
			`{"size":"720p","metadata":{"ratio":"adaptive"}}`},
		{"adaptive reference", flash, `{"ratio":"adaptive","content":` + video + `}`,
			`{"size":"720p","metadata":{"ratio":"adaptive","content":` + video + `}}`},
		{"unframed reference", flash, `{"content":` + video + `}`, `{"size":"720p","metadata":{"content":` + video + `}}`},
		{"audio without framing", flash, `{"ratio":"adaptive","content":[{"type":"audio_url","role":"reference_audio","audio_url":{"url":"https://cdn.example.org/clip.wav"}}]}`, ""},
		{"adaptive last frame alone", "happywan", `{"ratio":"adaptive","content":[` + last + `]}`, ""},
		{"adaptive frame with explicit pixels", flash, `{"size":"1280x720","ratio":"adaptive","content":[` + first + `]}`, ""},
		{"adaptive", flash, `{"size":"1280x720","ratio":"adaptive"}`, ""},
		{"smart duration", flash, `{"seconds":-1,"size":"1280x720"}`, ""},
		{"nondefault vendor option", "happywan", `{"ratio":"16:9","parameters":{"output_format":"mov"}}`, ""},
		{"duplicate", "happywan", `{"ratio":"16:9","watermark":false,"parameters":{"watermark":true}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"model": tc.model, "prompt": "water", "seconds": 5}
			require.NoError(t, common.UnmarshalJsonStr(tc.options, &body))
			var intent struct {
				Body map[string]any `json:"requestBody"`
			}
			err := plugin.Engine.CallPathInto(t.Context(), &intent, "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": tc.model, "body": map[string]any{"kind": "json", "value": body},
			})
			if tc.want == "" {
				require.ErrorContains(t, err, "requires the official video channel")
				return
			}
			require.NoError(t, err)
			for _, key := range []string{"model", "seconds", "prompt"} {
				assert.EqualValues(t, body[key], intent.Body[key])
				delete(intent.Body, key)
			}
			encoded, err := common.Marshal(intent.Body)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(encoded))
		})
	}

	for _, tc := range []struct {
		name   string
		fields map[string]string
		want   int
	}{
		{"form expiry", map[string]string{"execution_expires_after": "3600"}, 3600},
		{"form metadata_json", map[string]string{"metadata_json": `{"execution_expires_after":7200}`}, 7200},
		{"conflicting form metadata", map[string]string{"metadata": `{"generate_audio":false}`, "metadata_json": `{"execution_expires_after":7200}`}, 0},
		{"duplicate form expiry", map[string]string{"execution_expires_after": "3600", "metadata_json": `{"execution_expires_after":7200}`}, 0},
		{"quoted expiry in form metadata", map[string]string{"metadata": `{"execution_expires_after":"3600"}`}, 0},
		{"decimal", map[string]string{"execution_expires_after": "3600.0"}, 0},
		{"exponent", map[string]string{"execution_expires_after": "3.6e3"}, 0},
		{"suffix", map[string]string{"execution_expires_after": "3600s"}, 0},
		{"hex", map[string]string{"execution_expires_after": "0x1000"}, 0},
		{"whitespace", map[string]string{"execution_expires_after": " 3600"}, 0},
		{"negative", map[string]string{"execution_expires_after": "-3600"}, 0},
		{"zero", map[string]string{"execution_expires_after": "0"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string][]string{"model": {flash}, "prompt": {"water"}, "seconds": {"5"}, "ratio": {"16:9"}}
			for name, value := range tc.fields {
				fields[name] = []string{value}
			}
			var intent struct {
				Body struct {
					Metadata map[string]any `json:"metadata"`
				} `json:"requestBody"`
			}
			err := plugin.Engine.CallPathInto(t.Context(), &intent, "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": flash, "body": map[string]any{"kind": "multipart", "fields": fields},
			})
			if tc.want == 0 {
				require.ErrorContains(t, err, "requires the official video channel")
				return
			}
			require.NoError(t, err)
			assert.EqualValues(t, tc.want, intent.Body.Metadata["execution_expires_after"])
		})
	}
}
