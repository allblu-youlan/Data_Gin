package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"
)

// Recovery 使用 zap.Error() 来记录 Panic 和 call stack
// 参考：gin.Recovery()
func Recovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if err := recover(); err != nil {
				if responses.IsNoticeRequest(c.Request) {
					responses.New(c).ToSafeErrorResponse(errcode.InternalServerError, "服务暂时不可用")
					return
				}

				// 仅记录脱敏后的请求行和请求头，禁止 panic 日志读取请求体。
				httpRequest := recoveryRequestSummary(c.Request)

				// 链接中断，客户端中断连接为正常行为，不需要记录堆栈信息
				var brokenPipe bool
				if ne, ok := err.(*net.OpError); ok {
					if se, ok := ne.Err.(*os.SyscallError); ok {
						errStr := strings.ToLower(se.Error())
						if strings.Contains(errStr, "broken pipe") || strings.Contains(errStr, "connection reset by peer") {
							brokenPipe = true
						}
					}
				}
				// 链接中断的情况
				if brokenPipe {
					logger.Warn(
						c.Request.URL.Path,
						zap.Time("time", time.Now()),
						zap.Any("error", err),
						zap.String("request", string(httpRequest)),
					)
					responses.MarkRequestErrorLogged(c)
					_ = c.Error(err.(error))
					c.Abort()
					// 链接已断开，无法写状态码
					return
				}

				// 如果不是链接中断，就开始记录堆栈信息
				logger.Error("recovery from panic",
					zap.Time("time", time.Now()),               // 记录时间
					zap.Any("error", err),                      // 记录错误信息
					zap.String("request", string(httpRequest)), // 请求信息
					// fmt.Println(zap.Stack("stacktrace").String)  // 可以打印出调用堆栈信息
					zap.Stack("stacktrace"), // 调用堆栈信息
				)
				responses.MarkRequestErrorLogged(c)

				// 返回 500 状态码
				responses.New(c).ToErrorResponse(errcode.InternalServerError.WithDetails(fmt.Sprintf("recovery panic err: %v", err)))
				c.Abort()
			}
		}()

		c.Next()
	}
}

func recoveryRequestSummary(request *http.Request) string {
	if request == nil {
		return ""
	}
	cloned := request.Clone(request.Context())
	cloned.Body = nil
	cloned.GetBody = nil
	cloned.Header = sanitizedAccessLogHeaders(request.Header)
	if request.URL != nil {
		requestURL := *request.URL
		requestURL.RawQuery = sanitizedAccessLogValues(request.URL.Query()).Encode()
		cloned.URL = &requestURL
		cloned.RequestURI = requestURL.RequestURI()
	}
	dump, err := httputil.DumpRequest(cloned, false)
	if err != nil {
		return "[request metadata unavailable]"
	}
	return string(dump)
}
