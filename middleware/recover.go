package middleware

import (
	"net/http"
	"runtime/debug"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func RelayPanicRecover() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if err := recover(); err != nil {
				common.SysLog(common.LogText("panic detected: %v", err))
				common.SysLog(common.LogText("stacktrace from panic: %s", string(debug.Stack())))
				RespondPanic(c)
			}
		}()
		c.Next()
	}
}

// Never append JSON to a committed stream, or expose panic details to clients.
func RespondPanic(c *gin.Context) {
	c.Abort()
	if c.Writer.Written() {
		return
	}
	code := common.MarkLocalError(c, http.StatusInternalServerError, "server_error")
	c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{
		"type": "new_api_panic", "code": code, "message": "Internal server error",
	}})
}
