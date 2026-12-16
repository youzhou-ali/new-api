package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func abortWithOpenAiMessage(c *gin.Context, statusCode int, message string, code ...types.ErrorCode) {
	codeStr := ""
	if len(code) > 0 {
		codeStr = string(code[0])
	}
	userId := c.GetInt("id")
	_, preparedPluginRoute := c.Get(pluginruntime.ContextKeyRouteRequest)
	if !preparedPluginRoute || !RespondTaskPluginError(c, &dto.TaskError{
		Code:       codeStr,
		Message:    message,
		StatusCode: statusCode,
	}) {
		codeStr = common.MarkLocalError(c, statusCode, codeStr)
		body := gin.H{
			"error": gin.H{
				"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
				"type":    "new_api_error",
				"code":    codeStr,
			},
		}
		if _, pinned := c.Get(pluginruntime.ContextKeyPinnedEndpoint); pinned && c.FullPath() == "/v1/video/generations" {
			body["code"], body["message"], body["data"] = codeStr, message, nil
		}
		c.JSON(statusCode, body)
	}
	c.Abort()
	logger.LogError(c.Request.Context(), common.LogText("user %d | %s", userId, message))
}

// invalidRequestStatus is the status of a request whose body could not be
// read or parsed: 413 when the body exceeds MAX_REQUEST_BODY_MB, else 400.
func invalidRequestStatus(err error) int {
	if common.IsRequestBodyTooLargeError(err) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func abortWithMidjourneyMessage(c *gin.Context, statusCode int, code int, description string) {
	common.MarkLocalError(c, statusCode, "")
	c.JSON(statusCode, gin.H{
		"description": description,
		"type":        "new_api_error",
		"code":        code,
	})
	c.Abort()
	logger.LogError(c.Request.Context(), description)
}

// ErrorHeaders covers status-only handlers (including framework and plugin
// errors). It never buffers, inspects or rewrites a response body.
func ErrorHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		writer := &errorHeaderWriter{ResponseWriter: c.Writer}
		c.Writer = writer
		c.Next()
		// Gin can defer the implicit 404/405 until after the chain returns.
		if !writer.Written() && writer.Status() >= 400 {
			writer.markStatus(writer.Status())
		}
	}
}

type errorHeaderWriter struct {
	gin.ResponseWriter
	fallback string
}

// Keep http.ResponseController deadlines, flushing and upgrades reachable.
func (w *errorHeaderWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *errorHeaderWriter) WriteHeader(status int) {
	if !w.Written() && status > 0 {
		w.markStatus(status)
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *errorHeaderWriter) markStatus(status int) {
	h := w.Header()
	if w.fallback != "" && h.Get(common.RelayErrorCodeHeader) == w.fallback && h.Get(common.RelayErrorSourceHeader) == "relay" {
		h.Del(common.RelayErrorCodeHeader)
		h.Del(common.RelayErrorSourceHeader)
	}
	w.fallback = ""
	if status >= 400 && h.Get(common.RelayErrorSourceHeader) == "" {
		w.fallback = common.LocalErrorCode(status, "")
		h.Set(common.RelayErrorSourceHeader, "relay")
		h.Set(common.RelayErrorCodeHeader, w.fallback)
	}
}
