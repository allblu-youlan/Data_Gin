package middleware

import (
	"time"

	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// NoticePrivacy must run before any request or response capture, including
// authentication failures and unknown paths under the notice endpoint.
func NoticePrivacy() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !responses.IsNoticeRequest(c.Request) {
			c.Next()
			return
		}
		id := uuid.NewString()
		c.Set("request_id", id)
		c.Header("X-Request-ID", id)
		started := time.Now()
		c.Next()
		if logger.Logger != nil {
			logger.Info("专机通知请求", zap.String("request_id", id), zap.Int("status", c.Writer.Status()), zap.Duration("elapsed", time.Since(started)))
		}
	}
}
