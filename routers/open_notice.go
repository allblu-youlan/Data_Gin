package routers

import (
	"net/netip"
	"os"
	"strings"

	"gin-biz-web-api/internal/controller/data_ctrl"
	"gin-biz-web-api/internal/middleware"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
)

func registerOpenNoticeRoutes(api *gin.RouterGroup) {
	registerNoticeIntake(api, middleware.LimitOpenAPIIP("notice", "300-M"), middleware.LimitOpenAPIUserRoute("notice", "30-M"),
		data_svc.NewOfficeMessageService().AcceptNotice)
}

func registerNoticeIntake(api *gin.RouterGroup, ip, user gin.HandlerFunc, accept data_ctrl.NoticeAcceptor) {
	api.POST("/open/notice-events", noticeHTTPS(os.Getenv("NOTICE_TRUSTED_PROXY_CIDRS")), ip,
		middleware.AuthOpenToken(), middleware.RequirePermission(model.PermissionNoticeReport), user, data_ctrl.OpenNoticeHandler(accept))
}

// Only trust the immediate TLS terminator, never a client-provided forwarding
// chain. An empty or invalid allowlist permits only direct TLS.
func noticeHTTPS(cidrs string) gin.HandlerFunc {
	var proxies []netip.Prefix
	for _, raw := range strings.Split(cidrs, ",") {
		if prefix, err := netip.ParsePrefix(strings.TrimSpace(raw)); err == nil && prefix.Bits() > 0 {
			proxies = append(proxies, prefix)
		}
	}
	return func(c *gin.Context) {
		r := c.Request
		if r.TLS != nil {
			c.Next()
			return
		}
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err == nil && len(r.Header.Values("X-Forwarded-Proto")) == 1 && r.Header.Get("X-Forwarded-Proto") == "https" {
			for _, p := range proxies {
				if p.Contains(peer.Addr().Unmap()) {
					c.Next()
					return
				}
			}
		}
		responses.New(c).ToSafeErrorResponse(errcode.Forbidden, "仅支持 HTTPS")
	}
}
