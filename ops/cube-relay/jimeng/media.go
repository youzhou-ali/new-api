package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	model20            = "doubao-seedance-2-0-260128"
	model25            = "doubao-seedance-2-5-260628"
	happyWan           = "happywan"
	maxPayload         = 96 << 20
	officialVideoLimit = 200 << 20
)

type mediaLimits struct {
	seconds, prompt, total, images, videos, audio int
	allowAudioOnly, omniReference                 bool
}

type videoProfile struct {
	model string
	sizes []string
	mediaLimits
	fileLimits
}

type fileLimits struct {
	refImage, video int64
	webm            bool
}

var errReferenceUnsupported = errors.New("reference outside canvas limits")

// Keep the same intersection as the public jimeng-cli task plugin. The
// bridge checks it again before uploading references or reserving credits.
var (
	seed20        = mediaLimits{seconds: 15, prompt: 4000, total: 12, images: 9, videos: 3, audio: 3}
	seed25        = mediaLimits{seconds: 30, prompt: 15000, total: 50, images: 30, videos: 10, audio: 10, allowAudioOnly: true, omniReference: true}
	flash         = mediaLimits{seconds: 30, prompt: 15000, total: 20, images: 10, videos: 5, audio: 5, allowAudioOnly: true, omniReference: true}
	wan           = mediaLimits{seconds: 45, prompt: 20000, total: 70, images: 50, videos: 10, audio: 10}
	files20       = fileLimits{refImage: 50 << 20, video: 50 << 20, webm: true}
	files25       = fileLimits{refImage: 50 << 20, video: officialVideoLimit, webm: true}
	files26       = fileLimits{refImage: 30 << 20, video: officialVideoLimit}
	videoProfiles = map[string]videoProfile{
		model20:                            {"seedance_2.0_vip", []string{"480p", "720p", "1080p", "4k"}, seed20, files20},
		"doubao-seedance-2-0-fast-260128":  {"seedance_2.0_fast_vip", []string{"480p", "720p"}, seed20, files20},
		"doubao-seedance-2-0-mini-260615":  {"seedance_2.0_mini", []string{"480p", "720p"}, seed20, files20},
		model25:                            {"seedance_2.5", []string{"480p", "720p", "1080p"}, seed25, files25},
		"doubao-seedance-2-5-flash-261115": {"seedance_2.5_flash", []string{"480p", "720p"}, flash, files25},
		"doubao-seedance-2-6-261215":       {"seedance_2.6", []string{"720p", "1080p", "4k"}, seed25, files26},
		"doubao-seedance-2-6-flash-261215": {"seedance_2.6_flash", []string{"720p", "1080p"}, flash, files26},
		happyWan:                           {"dreamina_happywan", []string{"480p", "720p", "1080p"}, wan, files26},
	}
)

type source struct {
	URL string `json:"url"`
}
type material struct {
	Type  string  `json:"type"`
	Role  string  `json:"role"`
	Image *source `json:"image_url,omitempty"`
	Video *source `json:"video_url,omitempty"`
	Audio *source `json:"audio_url,omitempty"`
}

func (m material) media() (string, string) {
	switch {
	case m.Type == "image_url" && m.Image != nil && m.Video == nil && m.Audio == nil && slices.Contains([]string{"first_frame", "last_frame", "reference_image"}, m.Role):
		return "image", m.Image.URL
	case m.Type == "video_url" && m.Video != nil && m.Image == nil && m.Audio == nil && m.Role == "reference_video":
		return "video", m.Video.URL
	case m.Type == "audio_url" && m.Audio != nil && m.Image == nil && m.Video == nil && m.Role == "reference_audio":
		return "audio", m.Audio.URL
	}
	return "", ""
}

type request struct {
	Model    string `json:"model"`
	Prompt   string `json:"prompt"`
	Seconds  int    `json:"seconds"`
	Size     string `json:"size"`
	Metadata struct {
		ReferenceTaskType     *string    `json:"reference_task_type,omitempty"`
		OmniReferenceTaskType *string    `json:"omni_reference_task_type,omitempty"`
		Ratio                 string     `json:"ratio"`
		Audio                 *bool      `json:"generate_audio,omitempty"`
		Watermark             bool       `json:"watermark,omitempty"`
		LastFrame             bool       `json:"return_last_frame,omitempty"`
		Content               []material `json:"content,omitempty"`
		// Distinguish an omitted Ark timeout from an explicit JSON null.
		ExecutionExpiresAfter json.RawMessage `json:"execution_expires_after,omitempty"`
	} `json:"metadata"`
}

var videoRatios = []string{"21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}

// Encoded dimensions can be rounded to codec block boundaries. Don't snap a
// custom crop to the nearest preset outside the existing 2% frame tolerance.
func mediaRatio(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	for _, ratio := range videoRatios {
		w, h, _ := strings.Cut(ratio, ":")
		rw, _ := strconv.Atoi(w)
		rh, _ := strconv.Atoi(h)
		if math.Abs(float64(width)*float64(rh)/(float64(height)*float64(rw))-1) <= 0.02 {
			return ratio
		}
	}
	return ""
}

var numericRatio = regexp.MustCompile(`([0-9]+)[ \t]*[:：][ \t]*([0-9]+)`)
var ratioLabel = regexp.MustCompile(`(?i)(?:^|[，。；,;、（(\n]|(?:画幅|宽高比|纵横比|长宽比|比例|竖屏|横屏|竖版|横版|输出|--ar|\bratio|\bportrait|\blandscape)[ \t]*(?:为|是|设为|[:：=])?)[ \t]*$`)
var ratioEnd = regexp.MustCompile(`^(?:$|[\s，。；,;、）)]|\.(?:$|\s))`)
var ratioSuffix = regexp.MustCompile(`^[ \t]*的?[ \t]*(?:竖屏|横屏|竖版|横版|画幅|宽高比|视频|构图)`)
var negativeRatio = regexp.MustCompile(`(?i)(?:不要|避免|禁止|取消|不使用|\bnot\b|\bavoid\b)[^，。；,;\n]{0,16}$`)

// A missing hint allows inference from visual references. A conflicting or
// ambiguous hint must defer to the official model, even if images are present.
func promptRatio(prompt string) (string, bool) {
	ratio := ""
	start := 0
	for _, m := range numericRatio.FindAllStringSubmatchIndex(prompt, -1) {
		value := prompt[m[2]:m[3]] + ":" + prompt[m[4]:m[5]]
		before, after := prompt[start:m[0]], prompt[m[1]:]
		labeled := ratioLabel.MatchString(before) && ratioEnd.MatchString(after) || ratioSuffix.MatchString(after)
		if !labeled || negativeRatio.MatchString(before) || !slices.Contains(videoRatios, value) || (ratio != "" && value != ratio) {
			return "", false
		}
		ratio = value
		start = m[1]
	}
	return ratio, true
}

var portraitHint = regexp.MustCompile(`(?i)竖屏|竖版|\bportrait\b|\bvertical\b`)
var landscapeHint = regexp.MustCompile(`(?i)横屏|横版|\blandscape\b|\bhorizontal\b`)

// Orientation by itself cannot distinguish e.g. 9:16 from 3:4.
func matchesOrientation(prompt, ratio string) bool {
	return (!portraitHint.MatchString(prompt) || ratio == "9:16" || ratio == "3:4") &&
		(!landscapeHint.MatchString(prompt) || ratio == "16:9" || ratio == "4:3" || ratio == "21:9")
}

// Keep the original metadata unchanged for a possible official replay.
func (r *request) fixedRatio() string {
	if r.Metadata.Ratio == "adaptive" {
		return ""
	}
	return r.Metadata.Ratio
}

func (r *request) spec() (model, mode string, ok bool) {
	profile, known := videoProfiles[r.Model]
	if !known {
		return
	}
	if raw := r.Metadata.ExecutionExpiresAfter; raw != nil {
		expiry, err := strconv.Atoi(string(raw))
		if !strings.HasPrefix(r.Model, "doubao-seedance-") || err != nil || expiry < 3600 || expiry > 259200 {
			return
		}
	}
	model = profile.model
	refs := r.Metadata.Content
	hasReferences := len(refs) > 0 && refs[0].Role != "first_frame"
	if task := r.Metadata.ReferenceTaskType; task != nil &&
		(r.Model != happyWan || *task != "reference" || !hasReferences) {
		return
	}
	if task := r.Metadata.OmniReferenceTaskType; task != nil &&
		(!profile.omniReference || *task != "reference" || !hasReferences) {
		return
	}
	ratio := r.fixedRatio()
	if r.Metadata.Watermark || r.Seconds < 4 || r.Seconds > profile.seconds || !slices.Contains(profile.sizes, r.Size) ||
		(ratio != "" && !slices.Contains(videoRatios, ratio)) ||
		len(refs) > profile.total || strings.TrimSpace(r.Prompt) == "" || strings.ContainsAny(r.Prompt, "\x00") || len([]rune(r.Prompt)) > profile.prompt {
		return
	}
	if len(refs) == 0 {
		return model, "t2v", ratio != "" || numericRatio.MatchString(r.Prompt)
	}
	var frames, images, videos, audio int
	for i, m := range refs {
		kind, s := m.media()
		if s == "" {
			return
		}
		switch kind {
		case "image":
			images++
		case "video":
			videos++
		case "audio":
			audio++
		}
		if m.Role == "first_frame" || m.Role == "last_frame" {
			if i != frames || i > 1 || (i == 0) != (m.Role == "first_frame") {
				return
			}
			frames++
		}
	}
	if frames > 0 {
		return model, "first_last_frame", frames == len(refs)
	}
	return model, "m2v", images <= profile.images && videos <= profile.videos && audio <= profile.audio && (profile.allowAudioOnly || images+videos > 0)
}

// Resolve once and dial the checked IP. Never use a system proxy, redirects,
// URL credentials, private ranges, cloud metadata endpoints or arbitrary ports.
func publicIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16"} {
		if netip.MustParsePrefix(cidr).Contains(addr) {
			return false
		}
	}
	return addr.Is4() || netip.MustParsePrefix("2000::/3").Contains(addr)
}

var mediaClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{
		DisableCompression:    true,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 45 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || port != "443" {
				return nil, errors.New("invalid reference address")
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !publicIP(ip) {
					return nil, errors.New("private reference address")
				}
			}
			dial := net.Dialer{Timeout: 8 * time.Second}
			for _, ip := range ips {
				if conn, err := dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
					return conn, nil
				}
			}
			return nil, errors.New("reference unavailable")
		}},
}

// Both official video APIs accept these additional image formats by URL.
// Check structural offsets against the file length, not just the signature.
func officialImage(header []byte, size int64) bool {
	switch string(header[:4]) {
	case "II*\x00", "MM\x00*":
		var order binary.ByteOrder = binary.LittleEndian
		if header[0] == 'M' {
			order = binary.BigEndian
		}
		offset := int64(order.Uint32(header[4:]))
		if offset < 8 || offset+18 > size {
			return false
		}
		if offset+2 <= int64(len(header)) {
			entries := int64(order.Uint16(header[offset:]))
			return entries > 0 && offset+2+12*entries+4 <= size
		}
		return true
	case "GIF8":
		// The first block after the optional global palette must be an
		// image descriptor or extension, never just a logical screen.
		offset := 13
		if header[10]&0x80 != 0 {
			offset += 3 * (2 << (header[10] & 7))
		}
		return http.DetectContentType(header) == "image/gif" &&
			binary.LittleEndian.Uint16(header[6:]) > 0 && binary.LittleEndian.Uint16(header[8:]) > 0 &&
			int64(offset+10) < size && (offset >= len(header) || header[offset] == 0x2c || header[offset] == 0x21)
	}
	if string(header[:2]) == "BM" {
		offset := int64(binary.LittleEndian.Uint32(header[10:]))
		dib := int64(binary.LittleEndian.Uint32(header[14:]))
		return int64(binary.LittleEndian.Uint32(header[2:])) == size && dib >= 12 && offset >= 14+dib && offset < size
	}
	switch fileBrand(header) {
	case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		offset := binary.BigEndian.Uint32(header)
		if offset+8 > uint32(len(header)) {
			return false
		}
		next := int64(binary.BigEndian.Uint32(header[offset:]))
		return next >= 8 && int64(offset)+next <= size
	}
	return false
}

// Major brand in an ISO base media file's first file-type box.
func fileBrand(header []byte) string {
	size := binary.BigEndian.Uint32(header)
	if string(header[4:8]) != "ftyp" || size < 16 || size > uint32(len(header)) || size%4 != 0 {
		return ""
	}
	return string(header[8:12])
}

func sourceFile(ctx context.Context, m material, dir string, index int, model string) (string, error) {
	kind, raw := m.media()
	var reader io.Reader
	inline := strings.HasPrefix(raw, "data:")
	if inline {
		header, data, ok := strings.Cut(raw, ",")
		if !ok || !strings.HasPrefix(header, "data:"+kind+"/") || !strings.HasSuffix(header, ";base64") {
			return "", errors.New("invalid data URL")
		}
		reader = base64.NewDecoder(base64.StdEncoding, strings.NewReader(data))
	} else {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
			return "", errors.New("invalid reference URL")
		}
		timeout := 45 * time.Second
		if kind == "video" {
			// Allow a 200 MiB clip over a 5 Mbit/s link, including setup.
			timeout = 6 * time.Minute
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return "", err
		}
		resp, err := mediaClient.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", errors.New("reference HTTP error")
		}
		if kind == "video" && resp.ContentLength > officialVideoLimit {
			return "", errors.New("reference exceeds limit")
		}
		reader = resp.Body
	}
	profile := videoProfiles[model]
	limit := int64(50 << 20) // first and last frames
	switch kind {
	case "video":
		limit = profile.video
	case "image":
		if m.Role == "reference_image" {
			limit = profile.refImage
		}
	case "audio":
		limit = 15 << 20
	}
	header := make([]byte, 512)
	if _, err := io.ReadFull(reader, header); err != nil {
		return "", err
	}
	mime := http.DetectContentType(header)
	ext := map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "video/mp4": "mp4", "video/webm": "webm", "audio/wave": "wav", "audio/mpeg": "mp3"}[mime]
	// An official-only image is replayable only after the whole download
	// succeeds and stays within the provider's size limit.
	if kind == "image" && ext == "" && !inline {
		const maxImage = 30 << 20
		n, err := io.Copy(io.Discard, io.LimitReader(reader, maxImage+1-int64(len(header))))
		size := n + int64(len(header))
		if err == nil && (size < maxImage || model == happyWan && size == maxImage) && officialImage(header, size) {
			return "", errReferenceUnsupported
		}
		return "", errors.New("invalid reference image")
	}
	// Go's MP4 sniffer requires an mp4* brand. ISO-only MP4 and QuickTime
	// may omit it. Keep unfamiliar MP4s out of the CLI upload path.
	officialOnly := false
	if kind == "video" {
		switch fileBrand(header) {
		case "qt  ":
			mime, ext = "video/quicktime", "mov"
		case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso7", "iso8", "iso9", "avc1", "dash":
			if ext == "" {
				mime, ext, officialOnly = "video/mp4", "mp4", true
			}
		}
		if ext == "mp4" || ext == "mov" {
			limit = officialVideoLimit
		}
	}
	if kind == "audio" && header[0] == 0xff && header[1]&0xe0 == 0xe0 {
		mime = "audio/mpeg"
		ext = "mp3"
	}
	if ext == "" || !strings.HasPrefix(mime, kind+"/") || (ext == "webm" && !profile.webm) {
		return "", errors.New("unsupported reference format")
	}
	path := fmt.Sprintf("%s/%d.%s", dir, index, ext)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err = file.Write(header); err != nil {
		return "", err
	}
	n, err := io.Copy(file, io.LimitReader(reader, limit+1-int64(len(header))))
	if err != nil {
		return "", err
	}
	size := n + int64(len(header))
	if size > limit {
		return "", errors.New("reference exceeds limit")
	}
	if ext == "mp4" || ext == "mov" {
		if !checkMP4(path, true) {
			return "", errors.New("invalid reference video")
		}
		if officialOnly || size > profile.video {
			if inline {
				return "", errors.New("unsupported inline video")
			}
			return "", errReferenceUnsupported
		}
	}
	return path, nil
}
