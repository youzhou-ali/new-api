// Command jimeng is the single-writer, private companion to the jimeng-cli
// task plugin. Only the official CLI communicates with the user's account.
package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type server struct {
	ctx                              context.Context
	dir, binary, project, owner, key string
	seal                             cipher.AEAD
	mu                               sync.Mutex
	limits                           map[int]int // channel ID -> concurrency from the last authenticated poll
	wake                             chan struct{}
	single, daily                    int64
	firstScan                        bool
	blocked                          atomic.Bool
}

type result struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	Seconds       int    `json:"duration"`
	Size          string `json:"resolution"`
	LastFrameMIME string `json:"last_frame_mime,omitempty"`
}
type job struct {
	result
	Digest, Node, Submit, Resource, Day string
	Created, Ended                      int64
	Started, UnconfirmedSince           int64
	Reserved                            int64
	Spent                               *int64
	ServiceCode                         int
	Claimed                             bool
	ChannelID                           int  `json:",omitempty"`
	CLIOnly                             bool `json:",omitempty"`
	Mute                                bool `json:",omitempty"`
}

func (j *job) finish(status, reason string) {
	// A terminal failure can arrive after a restart. Never offer a paid
	// replay when the official provider cannot consume the original inputs.
	if status == "fallback" && j.CLIOnly {
		status = "failed"
	}
	j.Status = status
	j.Reason = reason
	j.Ended = time.Now().Unix()
}

// Keep the submit ID and reservation for reconciliation. Neither losing the
// receipt nor failing to download a finished video authorizes another run.
func (j *job) checkDeadline() {
	if j.Status != "running" {
		return
	}
	start := j.Started
	if start == 0 {
		start = j.Created // Records written before Started was persisted.
	}
	if time.Since(time.Unix(start, 0)) < 24*time.Hour &&
		(j.UnconfirmedSince == 0 || time.Since(time.Unix(j.UnconfirmedSince, 0)) < 15*time.Minute) {
		return
	}
	if j.Resource != "" {
		j.finish("failed", "download_failed")
	} else {
		j.finish("failed", "submission_unconfirmed")
	}
}

func (s *server) path(id, suffix string) string { return filepath.Join(s.dir, id+suffix) }
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (s *server) read(id string) (job, error) {
	var j job
	b, err := os.ReadFile(s.path(id, ".json"))
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	if err == nil && j.ID != id {
		err = errUnavailable
	}
	return j, err
}

func (s *server) save(j job) error {
	b, err := json.Marshal(j)
	if err == nil {
		err = atomicWrite(s.path(j.ID, ".json"), b)
	}
	if err != nil {
		log.Printf("job %s persistence failed", j.ID)
		return err
	}
	if j.Status == "failed" || j.Status == "succeeded" {
		os.Remove(s.path(j.ID, ".sealed"))
	}
	return nil
}
func (s *server) payload(id string) ([]byte, error) {
	b, err := os.ReadFile(s.path(id, ".sealed"))
	if err != nil {
		return nil, err
	}
	return s.seal.Open(nil, nil, b, []byte(id))
}
func (s *server) enqueue(id string, b []byte, r request) (job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := sha256.Sum256(b)
	digest := hex.EncodeToString(sum[:])
	prev, err := s.read(id)
	if err == nil {
		if prev.Digest != digest {
			return job{}, errConflict
		}
		return prev, nil
	}
	if !os.IsNotExist(err) {
		return job{}, err
	}
	j := job{result: result{ID: id, Status: "staged", Seconds: r.Seconds, Size: r.Size}, Digest: digest, Created: time.Now().Unix()}
	j.Mute = r.Metadata.Audio != nil && !*r.Metadata.Audio
	if r.Metadata.LastFrame {
		j.LastFrameMIME = "image/png"
		if r.Model == happyWan {
			j.LastFrameMIME = "image/jpeg"
		}
	}
	if err = atomicWrite(s.path(id, ".sealed"), s.seal.Seal(nil, nil, b, []byte(id))); err != nil {
		return job{}, err
	}
	if err = s.save(j); err != nil {
		return job{}, err
	}
	return j, nil
}

// Only records already persisted by New API can be polled. A lost submission
// response or a failed database insert must not spend the account's credits.
func (s *server) activate(id string, channelID, limit int) (job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.read(id)
	if err != nil {
		return job{}, err
	}
	if channelID == 0 {
		// A relay rollback must still drain queues created by a newer relay.
		channelID, limit = j.ChannelID, s.limits[0]
	} else if j.ChannelID != 0 && j.ChannelID != channelID {
		return job{}, errConflict
	}
	activated := j.Status == "staged"
	if activated {
		j.ChannelID = channelID
		j.Status = "queued"
		if err := s.save(j); err != nil {
			return job{}, err
		}
	}
	changed := channelID != 0 && s.limits[channelID] != limit
	if changed {
		s.limits[channelID] = limit
	}
	if activated || changed {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return j, nil
}

var errConflict = errors.New("duplicate task with different content")
var validID = regexp.MustCompile(`^task_[A-Za-z0-9_-]{16,80}$`)

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == "GET" && r.URL.Path == "/ready" {
		if s.blocked.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.key)) != 1 {
		w.WriteHeader(401)
		return
	}
	p := strings.Split(strings.TrimPrefix(r.URL.Path, "/jobs/"), "/")
	if !strings.HasPrefix(r.URL.Path, "/jobs/") || !validID.MatchString(p[0]) || len(p) > 2 {
		w.WriteHeader(404)
		return
	}
	id := p[0]
	if len(p) == 1 && r.Method == "POST" {
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayload))
		if err != nil {
			w.WriteHeader(413)
			return
		}
		var req request
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
			w.WriteHeader(400)
			return
		}
		if _, _, ok := req.spec(); !ok {
			w.WriteHeader(400)
			return
		}
		j, err := s.enqueue(id, b, req)
		if errors.Is(err, errConflict) {
			w.WriteHeader(409)
			return
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		reply(w, 202, j.result)
		return
	}
	if len(p) == 2 && p[1] == "poll" && r.Method == "POST" {
		var channelID, limit int
		channel, maxInFlight := r.Header.Get("X-Jimeng-Channel-ID"), r.Header.Get("X-Jimeng-Max-In-Flight")
		if channel != "" || maxInFlight != "" {
			var errID, errLimit error
			channelID, errID = strconv.Atoi(channel)
			limit, errLimit = strconv.Atoi(maxInFlight)
			if errID != nil || channelID <= 0 || errLimit != nil || limit < 1 || limit > 100 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		j, err := s.activate(id, channelID, limit)
		if errors.Is(err, errConflict) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if err != nil {
			w.WriteHeader(503)
			return
		}
		reply(w, 200, j.result)
		return
	}
	j, err := s.read(id)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if len(p) == 1 && r.Method == "GET" {
		reply(w, 200, j.result)
		return
	}
	if len(p) == 2 && j.Status == "succeeded" && (r.Method == "GET" || r.Method == "HEAD") {
		switch {
		case p[1] == "content":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeFile(w, r, s.path(id, ".mp4"))
			return
		case p[1] == "last_frame" && j.LastFrameMIME != "":
			w.Header().Set("Content-Type", j.LastFrameMIME)
			http.ServeFile(w, r, s.path(id, ".frame"))
			return
		}
	}
	if len(p) == 2 && p[1] == "claim" && j.Status == "fallback" && r.Method == "POST" {
		s.claim(w, id)
		return
	}
	w.WriteHeader(409)
}

// A single-use encrypted replay is released to the relay only after a
// confirmed fallback. A lost reply may strand a task, never start a second one.
func (s *server) claim(w http.ResponseWriter, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.payload(id)
	if err != nil {
		w.WriteHeader(409)
		return
	}
	// Persist ownership before releasing the body even if the host loses power.
	j, err := s.read(id)
	if err != nil || j.Status != "fallback" || j.Claimed {
		w.WriteHeader(409)
		return
	}
	j.Claimed = true
	if s.save(j) != nil || os.Remove(s.path(id, ".sealed")) != nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}

func newServer(ctx context.Context, dir, key string) (*server, error) {
	if len(key) < 32 || dir == "" {
		return nil, errors.New("private state directory and channel key required")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte("jimeng-request-v1:" + key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	// Older relays do not send a channel ID. Keep their original two slots.
	// Other queues wait for a fresh limit after restart, even if it is below
	// the default. Running jobs are always polled.
	return &server{ctx: ctx, dir: dir, key: key, seal: aead, wake: make(chan struct{}, 1), firstScan: true, limits: map[int]int{0: 2}}, nil
}

func (s *server) jobs() ([]job, error) {
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var jobs []job
	for _, file := range files {
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || !validID.MatchString(id) {
			continue
		}
		j, err := s.read(id)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

func today() string { return time.Now().In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly) }

func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (s *server) start(j *job, remaining int64) {
	b, err := s.payload(j.ID)
	var r request
	if err != nil || json.Unmarshal(b, &r) != nil {
		j.finish("failed", "storage_error")
		return
	}
	q, reason := s.prepare(j, r)
	if q.TotalMaxCredits != nil && ((s.single > 0 && *q.TotalMaxCredits > s.single) || (s.daily > 0 && *q.TotalMaxCredits > remaining)) {
		j.finish("failed", "budget_exceeded")
		return
	}
	if reason != "" {
		switch reason {
		case "login_unavailable", "insufficient_credits", "frame_ratio_unsupported", "reference_unsupported", "technical_failure":
			j.finish("fallback", reason)
		default:
			j.finish("failed", reason)
		}
		return
	}
	j.Reserved = *q.TotalMaxCredits
	j.Day = today()
	j.Node = q.Items[0].NodeID
	j.Submit = newUUID()
	s.run(j)
}

// Only the worker mutates existing jobs. Serialize canvas writes and
// recover remote generations via their original submit IDs.
func (s *server) step() error {
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	running, stalled := make(map[int]int), make(map[int]int)
	remaining := s.daily
	for _, j := range jobs {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if j.Status == "staged" && time.Since(time.Unix(j.Created, 0)) > 24*time.Hour {
			s.mu.Lock()
			current, err := s.read(j.ID)
			if err == nil && current.Status == "staged" {
				current.finish("failed", "not_activated")
				err = s.save(current)
			}
			s.mu.Unlock()
			if err != nil {
				return err
			}
		}
		if j.Ended > 0 && time.Since(time.Unix(j.Ended, 0)) > 24*time.Hour {
			os.Remove(s.path(j.ID, ".mp4"))
			if j.LastFrameMIME != "" {
				os.Remove(s.path(j.ID, ".frame"))
			}
			os.Remove(s.path(j.ID, ".partial.mp4"))
			os.Remove(s.path(j.ID, ".muted.mp4"))
			os.Remove(s.path(j.ID, ".sealed"))
		}
		if j.Status == "running" {
			before := j
			if s.firstScan {
				// Downtime is not a failed observation. Keep Started intact
				// so restarting cannot extend the absolute 24-hour deadline.
				j.UnconfirmedSince = 0
			}
			s.poll(&j)
			if s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			j.checkDeadline()
			if j != before {
				if err := s.save(j); err != nil {
					return err
				}
			}
			if j.Status == "running" {
				running[j.ChannelID]++
				if j.UnconfirmedSince > 0 {
					stalled[j.ChannelID]++
				}
			}
		}
		if j.Day == today() {
			if j.Spent != nil {
				remaining -= *j.Spent
			} else {
				remaining -= j.Reserved
			}
		}
	}
	s.firstScan = false
	// Apply the latest limit after the potentially slow CLI calls. A full
	// channel must not hold up another channel sharing the same bridge.
	s.mu.Lock()
	blocked := len(running) > 0
	for id, count := range running {
		// After a cut the old jobs drain above the new limit. A healthy
		// generation still making progress must not trigger paid routing.
		if limit := s.limits[id]; limit == 0 || stalled[id] < max(limit, count) {
			blocked = false
			break
		}
	}
	var next *job
	for i := range jobs {
		j := &jobs[i]
		if j.Status != "queued" || running[j.ChannelID] >= s.limits[j.ChannelID] {
			continue
		}
		if next == nil || j.Created < next.Created {
			next = j
		}
	}
	s.mu.Unlock()
	s.blocked.Store(blocked && next == nil)
	if next != nil {
		s.start(next, remaining)
		if s.ctx.Err() != nil {
			// Either this is still queued, or run persisted the submit ID.
			// A local shutdown must not become a paid failover.
			return s.ctx.Err()
		}
		if err = s.save(*next); err != nil {
			return err
		}
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *server) work() {
	tick := time.NewTicker(18 * time.Second)
	defer tick.Stop()
	for {
		if err := s.step(); err != nil {
			s.blocked.Store(true)
			log.Print("worker state unavailable")
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
	}
}

func limit(key string) int64 {
	v := os.Getenv(key)
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		log.Fatal("invalid ", key)
	}
	return n
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer cancel()
	s, err := newServer(ctx, os.Getenv("JIMENG_DIR"), os.Getenv("JIMENG_BRIDGE_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	lock, err := os.OpenFile(s.path("worker", ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		log.Fatal("cannot obtain exclusive worker lock")
	}
	defer lock.Close()
	s.binary = os.Getenv("JIMENG_BINARY")
	if s.binary == "" {
		s.binary = "dreamina-canvas"
	}
	s.project = os.Getenv("JIMENG_PROJECT")
	s.owner = os.Getenv("JIMENG_OWNER")
	if s.project == "" || s.owner == "" {
		log.Fatal("project and personal account ID required")
	}
	s.single = limit("JIMENG_SINGLE_CREDITS")
	s.daily = limit("JIMENG_DAILY_CREDITS")
	address := os.Getenv("JIMENG_LISTEN")
	if address == "" {
		address = "127.0.0.1:8197"
	}
	srv := http.Server{Addr: address, Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 2 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: time.Minute}
	s.blocked.Store(true)
	go s.work()
	go func() { <-ctx.Done(); srv.Close() }()
	if err = srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
