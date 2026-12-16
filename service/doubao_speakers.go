package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/volcengine"
	"golang.org/x/sync/singleflight"
)

const (
	SeedTTSModel       = "seed-tts-2.0"
	SeedTTS3Model      = "doubao-seed-tts-3.0"
	SeedTTS3ResourceID = "seed-tts-3.0"
	speakersURL        = "https://open.volcengineapi.com/?Action=ListSpeakers&Version=2025-05-20"
)

// Each catalog belongs to one upstream account and one model. Only the
// complete, unfiltered catalog is shared between authorized callers.
type SpeakerCatalog struct {
	accessKey, secretKey string
	resourceID           string
	refresh              singleflight.Group
	speakers             []Speaker
	expires              time.Time
	refreshErr           error
}

func NewSpeakerCatalog(accessKey, secretKey, resourceID string) *SpeakerCatalog {
	return &SpeakerCatalog{accessKey: accessKey, secretKey: secretKey, resourceID: resourceID}
}

type Speaker struct {
	Voice       string   `json:"voice"`
	Name        string   `json:"name"`
	Gender      string   `json:"gender"`
	Age         string   `json:"age"`
	Description string   `json:"description"`
	Categories  []string `json:"categories"`
	Tags        []string `json:"tags"`
	Languages   []string `json:"languages"`
	Emotions    []string `json:"emotions"`
	TrialURL    string   `json:"trial_url"`
}

type volcSpeaker struct {
	VoiceType, ResourceID, Status string
	Name, Gender, Age             string
	Description, TrialURL         string
	Categories                    []struct{ Categories []string }
	NormalLabels, SpecialLabels   []string
	Languages                     []struct{ Language string }
	Emotions                      []struct{ Value string }
}

func (v volcSpeaker) speaker() Speaker {
	s := Speaker{
		Voice: v.VoiceType, Name: v.Name, Age: v.Age, Description: v.Description, TrialURL: v.TrialURL,
		Categories: []string{}, Tags: append(append([]string{}, v.NormalLabels...), v.SpecialLabels...),
		Languages: []string{}, Emotions: []string{},
	}
	switch strings.ToLower(v.Gender) {
	case "男", "male":
		s.Gender = "male"
	case "女", "female":
		s.Gender = "female"
	}
	for _, group := range v.Categories {
		s.Categories = append(s.Categories, group.Categories...)
	}
	for _, lang := range v.Languages {
		s.Languages = append(s.Languages, strings.ToLower(lang.Language))
	}
	for _, emotion := range v.Emotions {
		s.Emotions = append(s.Emotions, emotion.Value)
	}
	return s
}

var ErrSpeakersNotConfigured = errors.New("speech catalog credentials missing")

func (catalog *SpeakerCatalog) List(ctx context.Context) ([]Speaker, error) {
	if catalog.accessKey == "" || catalog.secretKey == "" {
		return nil, ErrSpeakersNotConfigured
	}
	// All reads and writes to the cached snapshot use the same flight key.
	// A disconnected caller must not cancel another caller's refresh.
	result := catalog.refresh.DoChan(catalog.resourceID, func() (any, error) {
		if time.Now().Before(catalog.expires) {
			return catalog.speakers, catalog.refreshErr
		}
		refreshCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		catalog.speakers, catalog.refreshErr = catalog.fetch(refreshCtx)
		if catalog.refreshErr != nil {
			// Back off during outages without presenting expired voices as online.
			catalog.expires = time.Now().Add(15 * time.Second)
			logger.LogWarn(refreshCtx, common.LogText("Doubao speaker catalog refresh failed: %s", catalog.refreshErr.Error()))
			return nil, catalog.refreshErr
		}
		catalog.expires = time.Now().Add(time.Hour)
		return catalog.speakers, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.([]Speaker), nil
	}
}

// Match the voice IDs accepted by the doubao-speech synthesis route.
var (
	speechVoiceID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
	speechV3VoiceID = regexp.MustCompile(`^[A-Za-z0-9_\p{Han}-]{1,100}$`)
)

func (catalog *SpeakerCatalog) fetch(ctx context.Context) ([]Speaker, error) {
	speakers := make([]Speaker, 0)
	validID := speechVoiceID
	if catalog.resourceID == SeedTTS3ResourceID {
		validID = speechV3VoiceID
	}
	seen := make(map[string]bool)
	var received, expected int
	for page := 1; ; page++ {
		items, total, err := catalog.fetchPage(ctx, page)
		if err != nil {
			return nil, err
		}
		if page == 1 {
			expected = total
		}
		received += len(items)
		if total != expected || received > total || total > 10000 || (len(items) == 0 && received < total) {
			return nil, errors.New("invalid ListSpeakers pagination")
		}
		for _, item := range items {
			if item.Status != "online" || item.ResourceID != catalog.resourceID || !validID.MatchString(item.VoiceType) {
				continue
			}
			if seen[item.VoiceType] {
				return nil, errors.New("duplicate ListSpeakers page entry")
			}
			seen[item.VoiceType] = true
			speakers = append(speakers, item.speaker())
		}
		if received == total {
			if total > 0 && len(speakers) == 0 {
				return nil, errors.New("no compatible entries in ListSpeakers response")
			}
			return speakers, nil
		}
	}
}

func (catalog *SpeakerCatalog) fetchPage(ctx context.Context, page int) ([]volcSpeaker, int, error) {
	body, err := common.Marshal(map[string]any{
		"ResourceIDs": []string{catalog.resourceID}, "Page": page, "Limit": 100,
	})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, speakersURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	const contentType = "application/json; charset=UTF-8"
	headers, err := volcengine.SignV4(volcengine.SignRequest{
		Method: req.Method, URL: speakersURL, Body: string(body),
		Headers:   map[string]string{"Content-Type": contentType},
		AccessKey: catalog.accessKey, SecretKey: catalog.secretKey,
		Region: "cn-beijing", Service: "speech_saas_prod",
	}, time.Now)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", contentType)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	var data struct {
		ResponseMetadata struct {
			RequestID string
			Error     *struct{ Code string }
		}
		Result struct {
			Total    *int
			Speakers []volcSpeaker
		}
	}
	const maxPageBytes = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(raw) > maxPageBytes || common.Unmarshal(raw, &data) != nil {
		return nil, 0, fmt.Errorf("invalid ListSpeakers response (HTTP %d)", resp.StatusCode)
	}
	if failure := data.ResponseMetadata.Error; failure != nil {
		return nil, 0, fmt.Errorf("ListSpeakers HTTP %d code %q request %q", resp.StatusCode, failure.Code, data.ResponseMetadata.RequestID)
	}
	if resp.StatusCode != http.StatusOK || data.Result.Total == nil || data.Result.Speakers == nil {
		return nil, 0, fmt.Errorf("invalid ListSpeakers result (HTTP %d)", resp.StatusCode)
	}
	return data.Result.Speakers, *data.Result.Total, nil
}
