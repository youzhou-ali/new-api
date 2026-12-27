package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type receipt struct {
	Subject          struct{ Kind, UserID string } `json:"consumptionSubject"`
	UserID           json.Number
	Image            struct{ Width, Height int }
	AvailableCredits string
	ResourceID       string
	Node             struct {
		NodeID     string
		Generation struct {
			Mode, Model, Resolution, Ratio string
			DurationSeconds, OutputCount   int
			References                     []struct{ ID string }
		}
	}
	TotalMaxCredits *int64
	Confirmable     bool
	Items           []struct {
		NodeID, State string
		MaxCredits    *int64
		Error         struct{ Code int }
	}
	CreditCeiling           *int64
	CreditConfirmationToken string
	State, Status           string
	Resources               []struct {
		State, ResourceID string
		ServiceCode       int
	}
	CreditsAmount *int64
	Video         struct {
		Width, Height   int
		Resolution      string
		DurationSeconds float64
	}
}

const cliTimeout = -2

func (s *server) call(args ...string) (receipt, int) {
	var reply struct {
		OK    bool
		Data  receipt
		Error struct{ Code int }
	}
	ctx, cancel := context.WithTimeout(s.ctx, 100*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.binary, append([]string{"--format", "json", "--non-interactive"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "DREAMINA_CANVAS_NO_UPDATE_NOTIFIER=1", "DREAMINA_CANVAS_STATE_DIR=" + os.Getenv("DREAMINA_CANVAS_STATE_DIR")}
	b, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded && s.ctx.Err() == nil {
		return receipt{}, cliTimeout
	}
	if e, ok := err.(*exec.ExitError); ok && len(b) == 0 {
		b = e.Stderr
	}
	if json.Unmarshal(b, &reply) != nil {
		return receipt{}, -1
	}
	if err != nil || !reply.OK {
		return reply.Data, nonzero(reply.Error.Code)
	}
	return reply.Data, 0
}
func nonzero(code int) int {
	if code <= 0 {
		return -1
	}
	return code
}

func technicalFailure(code int) bool {
	return code == 500 || code == 502 || code == 503 || code == 504
}

// Canvas CLI 1.6.1 reports DNS, connection and request timeout errors as
// 40005, 40006 and 40008. They say nothing about acceptance after node run.
// In particular, never treat TLS verification failure (40007) as transient.
func retryablePreflight(code int) bool {
	return technicalFailure(code) || code == cliTimeout || code == 40005 || code == 40006 || code == 40008
}

// Only steps that cannot generate media may retry. Uploads and draft writes
// reuse the same operation IDs. Unknown and business errors fail closed.
func (s *server) preflight(args ...string) (receipt, int) {
	r, code := s.call(args...)
	if s.ctx.Err() == nil && retryablePreflight(code) {
		return s.call(args...)
	}
	return r, code
}

func preflightFailure(code int, reason string) string {
	if retryablePreflight(code) {
		return "technical_failure"
	}
	return reason
}

// prepare creates an inert draft. Only run(), after the durable reservation,
// is allowed to dispatch a billable operation.
func (s *server) prepare(j *job, r request) (receipt, string) {
	model, mode, ok := r.spec()
	if !ok {
		return receipt{}, "invalid_request"
	}
	account, code := s.preflight("auth", "account")
	if code == 40007 {
		return receipt{}, "connection_verification_failed"
	}
	loginUnavailable := code != 0 || account.UserID == ""
	if account.UserID != "" && account.UserID.String() != s.owner {
		return receipt{}, "owner_mismatch"
	}
	dir, err := os.MkdirTemp(s.dir, "refs-")
	if err != nil {
		return receipt{}, "storage_error"
	}
	defer os.RemoveAll(dir)
	ratio := r.fixedRatio()
	// The CLI requires node_ followed by ten lowercase Crockford digits.
	nodeID := make([]byte, 10)
	rand.Read(nodeID)
	for i, b := range nodeID {
		nodeID[i] = "0123456789abcdefghjkmnpqrstvwxyz"[b&31]
	}
	resolution := r.Size
	if r.Model == happyWan {
		resolution = strings.ToUpper(resolution)
	}
	args := []string{"node", "create", "video", "--mode", mode, "--project-id", s.project, "--title", "Cube · " + j.ID,
		"--node-id", "node_" + string(nodeID), "--update-id", newUUID(),
		"--model", model, "--duration", strconv.Itoa(r.Seconds), "--resolution", resolution,
		"--prompt=" + strings.ReplaceAll(r.Prompt, "{{", `\{{`)}
	// Check every reference before allowing a paid replay. An unsupported
	// first item must not hide a later denied URL or malformed download.
	paths := make([]string, len(r.Metadata.Content))
	officialOnly := false
	for i, m := range r.Metadata.Content {
		path, err := sourceFile(s.ctx, m, dir, i, r.Model)
		if errors.Is(err, errReferenceUnsupported) {
			officialOnly = true
			continue
		}
		if err != nil {
			return receipt{}, "invalid_media"
		}
		if m.Video != nil && (strings.HasPrefix(m.Video.URL, "data:") || strings.HasSuffix(path, ".webm")) {
			j.CLIOnly = true
		}
		paths[i] = path
	}
	if loginUnavailable {
		return receipt{}, "login_unavailable"
	}
	if officialOnly {
		return receipt{}, "reference_unsupported"
	}
	// Only first_last_frame follows the input automatically. For t2v and
	// m2v, omitting --ratio silently produces a 16:9 video.
	infer := ratio == "" && mode != "first_last_frame"
	if infer {
		ratio, ok = promptRatio(r.Prompt)
		if !ok || (ratio == "" && mode == "t2v") {
			return receipt{}, "frame_ratio_unsupported"
		}
	}
	checkReferences := infer && ratio == ""
	if j.Mute || j.LastFrameMIME != "" {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			if !j.Mute {
				return receipt{}, "last_frame_failed"
			}
			return receipt{}, "audio_removal_failed"
		}
	}
	var ids []string
	for i, path := range paths {
		m := r.Metadata.Content[i]
		kind, _ := m.media()
		up, c := s.preflight("resource", "upload", "--project-id", s.project, "--type", kind, "--file", path, "--resource-id", newUUID())
		if c != 0 || up.ResourceID == "" {
			return receipt{}, preflightFailure(c, "upload_failed")
		}
		// Fixed first frames must match. Without a prompt ratio, all visual
		// references must independently identify the same supported preset.
		if (m.Role == "first_frame" && ratio != "") || (checkReferences && kind != "audio") {
			src, code := s.preflight("resource", "get", "--resource-id", up.ResourceID, "--project-id", s.project)
			if code != 0 {
				return receipt{}, preflightFailure(code, "invalid_media")
			}
			width, height := src.Image.Width, src.Image.Height
			if kind == "video" {
				width, height = src.Video.Width, src.Video.Height
			}
			if m.Role == "first_frame" && (width < 1 || height < 1) {
				return receipt{}, "invalid_media"
			}
			match := mediaRatio(width, height)
			if match == "" || (ratio != "" && ratio != match) {
				return receipt{}, "frame_ratio_unsupported"
			}
			ratio = match
		}
		ids = append(ids, up.ResourceID)
		args = append(args, "--ref", "res:"+up.ResourceID)
	}
	if infer && (ratio == "" || !matchesOrientation(r.Prompt, ratio)) {
		return receipt{}, "frame_ratio_unsupported"
	}
	if ratio != "" {
		args = append(args, "--ratio", ratio)
	}
	draft, c := s.preflight(args...)
	if c != 0 || draft.Node.NodeID == "" {
		return receipt{}, preflightFailure(c, "draft_failed")
	}
	g := draft.Node.Generation
	if g.Model != model || g.Mode != mode || (ratio != "" && g.Ratio != ratio) || g.DurationSeconds != r.Seconds || !strings.EqualFold(g.Resolution, r.Size) || g.OutputCount != 1 || len(g.References) != len(ids) {
		return receipt{}, "draft_mismatch"
	}
	for i, ref := range g.References {
		if ref.ID != ids[i] {
			return receipt{}, "draft_mismatch"
		}
	}
	node := draft.Node.NodeID
	q, c := s.preflight("node", "quote", "--project-id", s.project, "--node-id", node)
	if c != 0 {
		return receipt{}, preflightFailure(c, "quote_failed")
	}
	if q.Subject.Kind != "personal" || q.Subject.UserID != account.UserID.String() {
		return receipt{}, "owner_mismatch"
	}
	if !q.Confirmable || len(q.Items) != 1 || q.Items[0].NodeID != node || q.TotalMaxCredits == nil ||
		*q.TotalMaxCredits < 0 || q.Items[0].MaxCredits == nil || *q.Items[0].MaxCredits != *q.TotalMaxCredits {
		return receipt{}, "invalid_quote"
	}
	balance, err := strconv.ParseInt(account.AvailableCredits, 10, 64)
	if err != nil {
		return receipt{}, "invalid_balance"
	}
	if balance < *q.TotalMaxCredits {
		return q, "insufficient_credits"
	}
	return q, ""
}

func (s *server) run(j *job) {
	approval, c := s.preflight("node", "confirm", "--project-id", s.project, "--node-id", j.Node, "--credit-ceiling", strconv.FormatInt(j.Reserved, 10))
	if c != 0 || approval.CreditCeiling == nil || *approval.CreditCeiling != j.Reserved || approval.CreditConfirmationToken == "" {
		j.Reserved = 0
		if retryablePreflight(c) {
			j.finish("fallback", "technical_failure")
		} else {
			j.finish("failed", "confirmation_failed")
		}
		return
	}
	j.Status = "running"
	j.Started = time.Now().Unix()
	j.UnconfirmedSince = j.Started
	if s.save(*j) != nil {
		j.Reserved = 0
		j.finish("failed", "storage_error")
		return
	}
	// A timeout or a lost receipt must never result in another node run.
	r, c := s.call("node", "run", "--project-id", s.project, "--node-id", j.Node, "--submit-id", j.Submit,
		"--credit-token", approval.CreditConfirmationToken)
	if len(r.Items) == 1 && r.Items[0].State == "rejected" {
		j.Reserved = 0
		j.reject(r.Items[0].Error.Code)
	} else if c != 0 {
		j.Reason = "checking_submission"
	}
}

func (j *job) reject(code int) {
	// Only explicit terminal technical errors can authorize a paid failover.
	// Unknown vendor, policy and moderation codes are deliberately excluded.
	if code == 20057 {
		j.finish("failed", "invalid_reference_video_resolution")
	} else if technicalFailure(code) {
		j.finish("fallback", "technical_failure")
	} else {
		j.finish("failed", "generation_rejected")
	}
	j.ServiceCode = code
}

func (s *server) poll(j *job) {
	if j.UnconfirmedSince == 0 {
		j.UnconfirmedSince = time.Now().Unix()
	}
	r, c := s.call("operation", "status", j.Submit, "--project-id", s.project)
	if c != 0 {
		return
	}
	if r.State == "canceled" || r.State == "cancelled" {
		j.finish("failed", "cancelled")
		return
	}
	if len(r.Resources) != 1 {
		if r.State == "failed" {
			j.finish("failed", "generation_failed")
		} else if activeState(r.State) {
			j.UnconfirmedSince = 0
			j.Reason = ""
		}
		return
	}
	res := r.Resources[0]
	if res.State == "canceled" || res.State == "cancelled" {
		j.finish("failed", "cancelled")
		return
	}
	if res.State == "failed" || r.State == "failed" {
		if res.ResourceID != "" {
			info, code := s.call("resource", "get", "--resource-id", res.ResourceID, "--project-id", s.project)
			if code == 0 && info.Status == "failed" {
				j.recordCharge(res.ResourceID, info)
			}
		}
		j.reject(res.ServiceCode)
		return
	}
	if res.State != "succeeded" || res.ResourceID == "" {
		if activeState(res.State) {
			j.UnconfirmedSince = 0
			j.Reason = ""
		}
		return
	}
	j.Resource = res.ResourceID
	info, c := s.call("resource", "get", "--resource-id", res.ResourceID, "--project-id", s.project)
	if c != 0 || info.Status != "success" {
		return
	}
	j.recordCharge(res.ResourceID, info)
	if info.Video.Resolution != "" && !strings.EqualFold(info.Video.Resolution, j.Size) ||
		info.Video.DurationSeconds > 0 && math.Abs(info.Video.DurationSeconds-float64(j.Seconds)) > 0.5 {
		j.finish("failed", "unexpected_video_specification")
		return
	}
	j.Reason = "downloading"
	dest := s.path(j.ID, ".mp4")
	if !validMP4(dest) {
		tmp := s.path(j.ID, ".partial.mp4")
		os.Remove(tmp)
		defer os.Remove(tmp)
		_, c = s.call("resource", "download", res.ResourceID, "--project-id", s.project, "--output", tmp)
		if c != 0 || !validMP4(tmp) {
			return
		}
		if j.Mute {
			muted := s.path(j.ID, ".muted.mp4")
			defer os.Remove(muted)
			if !removeAudio(s.ctx, tmp, muted) {
				// The generation already succeeded. Never replay or publish the original.
				j.finish("failed", "audio_removal_failed")
				return
			}
			tmp = muted
		}
		if os.Rename(tmp, dest) != nil {
			return
		}
	}
	if j.LastFrameMIME != "" && !extractLastFrame(s.ctx, dest, s.path(j.ID, ".frame"), j.LastFrameMIME) {
		// Do not expose incomplete results or authorize another generation.
		os.Remove(dest)
		j.finish("failed", "last_frame_failed")
		return
	}
	j.finish("succeeded", "")
}

func extractLastFrame(parent context.Context, src, dest, mime string) bool {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	codec := "png"
	if mime == "image/jpeg" {
		codec = "mjpeg"
	}
	// Limit the reverse filter to the final quarter second to bound memory
	// on 4K clips. Decode in presentation order without assuming a fixed FPS.
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror",
		"-protocol_whitelist", "file", "-filter_threads", "1", "-threads", "1", "-sseof", "-0.25", "-f", "mov", "-i", src,
		"-map", "0:V:0", "-vf", "reverse", "-frames:v", "1", "-threads", "1",
		"-c:v", codec, "-q:v", "2", "-f", "image2pipe", "-")
	cmd.Env = []string{}
	frame, err := cmd.Output()
	return err == nil && http.DetectContentType(frame) == mime && atomicWrite(dest, frame) == nil
}

// The CLI cannot disable audio during generation. Copy only the video packets.
func removeAudio(parent context.Context, src, dest string) bool {
	ctx, cancel := context.WithTimeout(parent, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-y",
		"-protocol_whitelist", "file", "-f", "mov", "-i", src, "-map", "0:V:0",
		"-c:v", "copy", "-an", "-map_chapters", "-1", "-movflags", "+faststart", dest)
	cmd.Env = []string{}
	return cmd.Run() == nil && validMP4(dest)
}

func activeState(state string) bool {
	switch state {
	case "queued", "pending", "submitted", "running", "processing", "generating", "in_progress":
		return true
	}
	return false
}

// The work's creditsAmount is independent of any later refund.
func (j *job) recordCharge(id string, info receipt) {
	j.Resource = id
	if info.CreditsAmount != nil && *info.CreditsAmount >= 0 && *info.CreditsAmount <= j.Reserved && (j.Spent == nil || *j.Spent != *info.CreditsAmount) {
		j.Spent = info.CreditsAmount
	}
}

func validMP4(path string) bool {
	return checkMP4(path, false)
}

func checkMP4(path string, reference bool) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || stat.Size() <= 1024 {
		return false
	}
	// The CLI produces a self-contained MP4. A partial file may still have a
	// valid ftyp header, so check every top-level box before serving it.
	var header [8]byte
	var movie, media bool
	for offset := int64(0); offset < stat.Size(); {
		remaining := stat.Size() - offset
		// Some reference encoders append a partial word after the last
		// complete box. A generated file must always end on a box boundary.
		if reference && remaining < 8 {
			return movie && media
		}
		if _, err = f.ReadAt(header[:], offset); err != nil {
			return false
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		if offset == 0 && kind != "ftyp" {
			return false
		}
		if reference && size == 0 && kind == "mdat" {
			// A final mdat may run to EOF. It must contain media bytes.
			return movie && remaining > 8
		}
		if size == 1 {
			if _, err = f.ReadAt(header[:], offset+8); err != nil {
				return false
			}
			size = int64(binary.BigEndian.Uint64(header[:]))
			if size < 16 {
				return false
			}
		}
		if size < 8 || size > remaining {
			return false
		}
		movie = movie || kind == "moov"
		media = media || kind == "mdat"
		offset += size
	}
	return movie && media
}

var errUnavailable = errors.New("state unavailable")
