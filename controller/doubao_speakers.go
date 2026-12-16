package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type speakerQuery struct {
	Model    string `json:"model"`
	Keyword  string `json:"keyword"`
	Gender   string `json:"gender"`
	Language string `json:"language"`
	Page     int32  `json:"page"`
	Limit    int32  `json:"limit"`
}

func (query speakerQuery) matches(s service.Speaker) bool {
	if query.Gender != "" && query.Gender != s.Gender || query.Language != "" && !slices.Contains(s.Languages, query.Language) {
		return false
	}
	if query.Keyword == "" {
		return true
	}
	contains := func(value string) bool { return strings.Contains(strings.ToLower(value), query.Keyword) }
	return contains(s.Name) || contains(s.Voice) || contains(s.Description) ||
		slices.ContainsFunc(s.Categories, contains) || slices.ContainsFunc(s.Tags, contains)
}

func canListSpeakers(c *gin.Context, modelName string) (bool, error) {
	if common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		allowed, _ := common.GetContextKeyType[map[string]bool](c, constant.ContextKeyTokenModelLimit)
		if !middleware.TokenModelLimitAllows(allowed, modelName) {
			return false, nil
		}
	}
	groups, err := getModelListGroups(c)
	if err != nil {
		return false, err
	}
	// The owner lookup treats an empty group filter as unrestricted.
	if len(groups.ownerGroups) == 0 {
		return false, nil
	}
	for _, group := range groups.ownerGroups {
		if group == "" || group != strings.TrimSpace(group) {
			return false, nil
		}
	}
	owners, err := model.GetPreferredModelOwnerChannelTypes([]string{modelName}, groups.ownerGroups)
	_, enabled := owners[modelName]
	return enabled, err
}

// DoubaoSpeakers uses the relay token's model permissions without creating a
// synthesis task, reserving quota or forwarding the caller's key upstream.
func DoubaoSpeakers() gin.HandlerFunc {
	accessKey, secretKey := os.Getenv("VOLCENGINE_SPEECH_ACCESS_KEY_ID"), os.Getenv("VOLCENGINE_SPEECH_SECRET_ACCESS_KEY")
	// ListSpeakers uses a different resource ID than the 3.0 synthesis API.
	catalogs := map[string]*service.SpeakerCatalog{
		service.SeedTTSModel:  service.NewSpeakerCatalog(accessKey, secretKey, service.SeedTTSModel),
		service.SeedTTS3Model: service.NewSpeakerCatalog(accessKey, secretKey, service.SeedTTS3ResourceID),
	}
	return func(c *gin.Context) {
		query := speakerQuery{Page: 1, Limit: 20}
		body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 8192))
		if common.IsRequestBodyTooLargeError(err) {
			respondPluginProtocolError(c, http.StatusRequestEntityTooLarge, "request_body_too_large", i18n.T(c, i18n.MsgSpeakersInvalidRequest))
			return
		}
		if err != nil || c.ContentType() != gin.MIMEJSON || common.Unmarshal(body, &query) != nil ||
			catalogs[query.Model] == nil || query.Page < 1 || query.Limit < 1 || query.Limit > 100 ||
			(query.Gender != "" && query.Gender != "male" && query.Gender != "female") {
			respondPluginProtocolError(c, http.StatusBadRequest, "invalid_request", i18n.T(c, i18n.MsgSpeakersInvalidRequest))
			return
		}

		allowed, err := canListSpeakers(c, query.Model)
		if err != nil {
			respondPluginProtocolError(c, http.StatusInternalServerError, "database_error", i18n.T(c, i18n.MsgDatabaseError))
			return
		}
		if !allowed {
			respondPluginProtocolError(c, http.StatusForbidden, "access_denied", i18n.T(c, i18n.MsgDistributorTokenModelForbidden, map[string]any{"Model": query.Model}))
			return
		}

		speakers, err := catalogs[query.Model].List(c.Request.Context())
		if err != nil {
			switch {
			case errors.Is(err, context.Canceled):
				return
			case errors.Is(err, service.ErrSpeakersNotConfigured):
				respondPluginProtocolError(c, http.StatusServiceUnavailable, "speakers_not_configured", i18n.T(c, i18n.MsgSpeakersNotConfigured))
			case errors.Is(err, context.DeadlineExceeded):
				common.MarkUpstreamError(c)
				respondPluginProtocolError(c, http.StatusGatewayTimeout, "speakers_timeout", i18n.T(c, i18n.MsgSpeakersTimeout))
			default:
				common.MarkUpstreamError(c)
				respondPluginProtocolError(c, http.StatusBadGateway, "speakers_upstream_failed", i18n.T(c, i18n.MsgSpeakersUpstreamFailed))
			}
			return
		}

		query.Keyword = strings.ToLower(strings.TrimSpace(query.Keyword))
		query.Language = strings.ToLower(strings.TrimSpace(query.Language))
		offset := int64(query.Page-1) * int64(query.Limit)
		items := make([]service.Speaker, 0, query.Limit)
		total := 0
		for _, speaker := range speakers {
			if !query.matches(speaker) {
				continue
			}
			if int64(total) >= offset && len(items) < int(query.Limit) {
				items = append(items, speaker)
			}
			total++
		}
		c.JSON(http.StatusOK, gin.H{
			"model": query.Model, "total": total, "page": query.Page, "limit": query.Limit, "speakers": items,
		})
	}
}
