package common

import (
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
)

// Only bounded, printable codes may be used in response headers. Vendor
// codes stay in the original protocol body, even if they look like ours.
var publicErrorCode = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,95}$`)

func LocalErrorCode(status int, code string) string {
	if status == http.StatusRequestEntityTooLarge {
		return "request_body_too_large"
	}
	switch code {
	case "plugin_request_invalid", "plugin_usage_invalid", "invalid_request_error":
		return "invalid_request"
	case "authentication_error":
		return "invalid_api_key"
	case "permission_denied":
		return "access_denied"
	case "task_not_exist":
		return "task_not_found"
	case "not_implemented":
		return "api_not_implemented"
	}
	if publicErrorCode.MatchString(code) {
		return code
	}
	switch status {
	case http.StatusUnauthorized:
		return "invalid_api_key"
	case http.StatusForbidden:
		return "access_denied"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusRequestTimeout:
		return "request_timeout"
	case http.StatusConflict:
		return "request_conflict"
	case http.StatusGone:
		return "resource_gone"
	case http.StatusUnsupportedMediaType:
		return "unsupported_media_type"
	case http.StatusRequestedRangeNotSatisfiable:
		return "range_not_satisfiable"
	case http.StatusTooManyRequests:
		return "rate_limit_exceeded"
	case http.StatusNotImplemented:
		return "api_not_implemented"
	case http.StatusBadGateway:
		return "bad_gateway"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	case http.StatusGatewayTimeout:
		return "gateway_timeout"
	}
	if status >= 500 {
		return "server_error"
	}
	if status >= 400 {
		return "invalid_request"
	}
	return "operation_failed"
}

func MarkLocalError(c *gin.Context, status int, code string) string {
	code = LocalErrorCode(status, code)
	if !c.Writer.Written() {
		c.Header(RelayErrorSourceHeader, "relay")
		c.Header(RelayErrorCodeHeader, code)
	}
	return code
}

func MarkUpstreamError(c *gin.Context) {
	if !c.Writer.Written() {
		c.Header(RelayErrorSourceHeader, "upstream")
		c.Header(RelayErrorCodeHeader, "upstream_error")
	}
}
