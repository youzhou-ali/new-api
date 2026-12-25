package billing_setting

import "github.com/QuantumNous/new-api/constant"

// deepSeekPeak is DeepSeek's peak window: Monday to Friday, 09:00-12:00 and
// 14:00-18:00 Beijing time. The Chinese public holidays DeepSeek bills
// off-peak are not known in advance and bill at peak here.
const deepSeekPeak = `weekday("Asia/Shanghai") >= 1 && weekday("Asia/Shanghai") <= 5 && ((hour("Asia/Shanghai") >= 9 && hour("Asia/Shanghai") < 12) || (hour("Asia/Shanghai") >= 14 && hour("Asia/Shanghai") < 18))`

const deepSeekFlashExpr = deepSeekPeak + ` ? tier("peak", p * 0.3 + cr * 0.006 + c * 1.2) : tier("off_peak", p * 0.15 + cr * 0.003 + c * 0.6)`

// Built-in token prices use actual USD per million tokens. Keep new model
// defaults here instead of splitting them across the legacy ratio tables.
var builtinBillingExpr = map[string]string{
	// https://platform.sandai.cn/docs/model-pricing/ — real-time MAGI-2,
	// CNY 0.50 per output second at CNY 7 per USD.
	"magi-2": `tier("standard", u("seconds") * 0.07142857142857142)`,
	// Ark Seedance: CNY per million tokens (without/with video input), converted
	// at CNY 7 per USD. The task editor reads literal USD/M token prices.
	// 2.6 Flash: 720p 28/17, 1080p 25/15.
	"doubao-seedance-2-6-flash-261215": `u("resolution") == "720p" && u("video_input") == "none" ? tier("720p·none", u("tokens") * 4 / 1000000) : ` +
		`u("resolution") == "720p" && u("video_input") == "video" ? tier("720p·video", u("tokens") * 2.4285714285714284 / 1000000) : ` +
		`u("resolution") == "1080p" && u("video_input") == "none" ? tier("1080p·none", u("tokens") * 3.5714285714285716 / 1000000) : ` +
		`tier("1080p·video", u("tokens") * 2.142857142857143 / 1000000)`,
	// 2.6: 720p 70/42, 1080p 77/46, 4k 31/19.
	"doubao-seedance-2-6-261215": `u("resolution") == "720p" && u("video_input") == "none" ? tier("720p·none", u("tokens") * 10 / 1000000) : ` +
		`u("resolution") == "720p" && u("video_input") == "video" ? tier("720p·video", u("tokens") * 6 / 1000000) : ` +
		`u("resolution") == "1080p" && u("video_input") == "none" ? tier("1080p·none", u("tokens") * 11 / 1000000) : ` +
		`u("resolution") == "1080p" && u("video_input") == "video" ? tier("1080p·video", u("tokens") * 6.571428571428571 / 1000000) : ` +
		`u("resolution") == "4k" && u("video_input") == "none" ? tier("4k·none", u("tokens") * 4.428571428571429 / 1000000) : ` +
		`tier("4k·video", u("tokens") * 2.7142857142857144 / 1000000)`,
	// 2.5 Flash: 480p and 720p 46/28.
	"doubao-seedance-2-5-flash-261115": `u("resolution") == "480p" && u("video_input") == "none" ? tier("480p·none", u("tokens") * 6.571428571428571 / 1000000) : ` +
		`u("resolution") == "480p" && u("video_input") == "video" ? tier("480p·video", u("tokens") * 4 / 1000000) : ` +
		`u("resolution") == "720p" && u("video_input") == "none" ? tier("720p·none", u("tokens") * 6.571428571428571 / 1000000) : ` +
		`tier("720p·video", u("tokens") * 4 / 1000000)`,
	// https://docs.volcengine.com/docs/doubao-voice/billing-instructions?lang=zh
	// Seed TTS 3.0 tasks cost CNY 1.50 per 10,000 billable characters.
	// kilochars is in thousands. Convert to USD at CNY 7 per USD.
	"doubao-seed-tts-3.0": `tier("standard", u("kilochars") * 0.02142857142857143)`,
	// https://console.volcengine.com/ark/region%3Acn-beijing/model/detail?name=doubao-seed-audio-1-5
	// CNY 6, 4, 0.35 and 1 per minute, respectively. The task pricing editor
	// expects literal USD/second rates (CNY/minute divided by 60 and 7).
	constant.SeedAudio15Model: `u("mode") == "reference_video" ? tier("reference_video", u("seconds") * 0.014285714285714285) : ` +
		`u("mode") == "dubbing_video" ? tier("dubbing_video", u("seconds") * 0.009523809523809525) : ` +
		`u("mode") == "separate_audio" ? tier("separate_audio", u("seconds") * 0.0008333333333333334) : ` +
		`tier("generate_audio", u("seconds") * 0.002380952380952381)`,
	// https://help.aliyun.com/zh/model-studio/model-pricing (Beijing, CNY 7 per USD).
	// HappyWan: CNY 0.30/0.60/1.20 per second of input and output at the output resolution.
	"happywan": `u("resolution") == "480P" ? tier("480P", u("seconds") * 0.04285714285714286) : ` +
		`u("resolution") == "720P" ? tier("720P", u("seconds") * 0.08571428571428572) : ` +
		`tier("1080P", u("seconds") * 0.17142857142857143)`,
	// Animate Mix: CNY 0.60/0.90 per output second for standard/professional.
	"wan2.2-animate-mix": `u("mode") == "wan-pro" ? tier("wan-pro", u("seconds") * 0.12857142857142856) : ` +
		`tier("wan-std", u("seconds") * 0.08571428571428572)`,
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-09-09).
	// The Images API reports image output in output_tokens, normalized to c.
	"gpt-image-2":            `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-sunburst": `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-flare":    `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	// https://developers.openai.com/api/docs/models/gpt-6-astra
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-10-22):
	// cc is the 30m cache write and cc12h the 12h write. The long-context
	// rates apply to the whole request.
	// Do not infer service-tier discounts from incoming request parameters:
	// channels filter service_tier by default, so it may not reach the upstream.
	"gpt-6-astra": `len <= 272000 ? tier("standard", p * 10 + c * 50 + cr * 1 + cc * 12.5 + cc12h * 25) : tier("long_context", p * 20 + c * 75 + cr * 2 + cc * 25 + cc12h * 50)`,
	// https://api-docs.deepseek.com/quick_start/pricing (2026-10-17). Off-peak
	// is half the peak price. deepseek-v4-flash and deepseek-v4-flash-vision-exp
	// run on V4.1 Flash and bill at the Flash price. Images bill as input
	// tokens, and there is no cache-write price.
	"deepseek-flash":               deepSeekFlashExpr,
	"deepseek-v4-flash":            deepSeekFlashExpr,
	"deepseek-v4-flash-vision-exp": deepSeekFlashExpr,
	"deepseek-v4-pro":              deepSeekPeak + ` ? tier("peak", p * 1.32 + cr * 0.044 + c * 3.96) : tier("off_peak", p * 0.66 + cr * 0.022 + c * 1.98)`,
	// The Search and Fetch API routing names: $0.75 per 1,000 successful
	// requests each, the same pricing page. The calls carry no tokens.
	constant.DeepSeekSearchModel: `tier("request", fixed(0.00075))`,
	constant.DeepSeekFetchModel:  `tier("request", fixed(0.00075))`,
	constant.WebFetchModel:       `tier("request", fixed(0))`,
}
