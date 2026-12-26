package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	model20    = "doubao-seedance-2-0-260128"
	model25    = "doubao-seedance-2-5-260628"
	maxPayload = 96 << 20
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
		Ratio   string     `json:"ratio"`
		Audio   *bool      `json:"generate_audio,omitempty"`
		Content []material `json:"content,omitempty"`
	} `json:"metadata"`
}

func (r *request) spec() (model, mode string, ok bool) {
	duration, images, videos, audio, total, promptLimit := 15, 9, 3, 3, 12, 4000
	switch r.Model {
	case model20:
		model = "seedance_2.0_vip"
	case model25:
		model = "seedance_2.5"
		duration, images, videos, audio, total, promptLimit = 30, 30, 10, 10, 50, 15000
	default:
		return
	}
	refs := r.Metadata.Content
	if r.Metadata.Ratio == "" && (len(refs) == 0 || refs[0].Role != "first_frame") {
		return
	}
	if r.Seconds < 4 || r.Seconds > duration || !slices.Contains([]string{"480p", "720p", "1080p", "4k"}, r.Size) ||
		!slices.Contains([]string{"", "21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}, r.Metadata.Ratio) ||
		(r.Metadata.Audio != nil && !*r.Metadata.Audio) || len(refs) > total || strings.TrimSpace(r.Prompt) == "" || strings.ContainsAny(r.Prompt, "\x00") || len([]rune(r.Prompt)) > promptLimit {
		return
	}
	if len(refs) == 0 {
		return model, "t2v", true
	}
	var frames, visual int
	for i, m := range refs {
		kind, s := m.media()
		if s == "" {
			return
		}
		switch kind {
		case "image":
			images--
			visual++
		case "video":
			videos--
			visual++
		case "audio":
			audio--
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
	return model, "m2v", images >= 0 && videos >= 0 && audio >= 0 && (r.Model == model25 || visual > 0)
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
	Timeout:       45 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport: &http.Transport{DisableCompression: true, DisableKeepAlives: true,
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

func sourceFile(ctx context.Context, m material, dir string, index int, model string) (string, error) {
	kind, raw := m.media()
	var reader io.Reader
	if strings.HasPrefix(raw, "data:") {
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
		reader = resp.Body
	}
	limit := int64(50 << 20)
	if kind == "video" && model == model25 {
		limit = 200 << 20
	}
	if kind == "audio" {
		limit = 15 << 20
	}
	header := make([]byte, 512)
	if _, err := io.ReadFull(reader, header); err != nil {
		return "", err
	}
	mime := http.DetectContentType(header)
	ext := map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "video/mp4": "mp4", "video/webm": "webm", "audio/wave": "wav", "audio/mpeg": "mp3"}[mime]
	// Go's MP4 sniffer does not recognize the QuickTime major brand.
	if kind == "video" && string(header[4:12]) == "ftypqt  " {
		size := binary.BigEndian.Uint32(header)
		if size >= 16 && size <= uint32(len(header)) && size%4 == 0 {
			mime, ext = "video/quicktime", "mov"
		}
	}
	if kind == "audio" && header[0] == 0xff && header[1]&0xe0 == 0xe0 {
		mime = "audio/mpeg"
		ext = "mp3"
	}
	if ext == "" || !strings.HasPrefix(mime, kind+"/") {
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
	if err != nil || n+int64(len(header)) > limit {
		return "", errors.New("reference exceeds limit or corrupt")
	}
	return path, nil
}
