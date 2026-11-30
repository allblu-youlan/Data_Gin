package data_svc

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"strconv"
	"strings"
)

// tableEmailSMTPFailure returns a diagnostic safe for both delivery history and
// worker logs. Server reply text can include credentials or recipient addresses.
func tableEmailSMTPFailure(err error) (detail string, permanent bool) {
	var reply *textproto.Error
	if !errors.As(err, &reply) {
		// gomail.Send formats the envelope or DATA error with %v. This path
		// always submits a single message, so only parse its exact prefix.
		if message, ok := strings.CutPrefix(err.Error(), "gomail: could not send email 1: "); ok {
			code, reason, _ := strings.Cut(message, " ")
			if number, parseErr := strconv.Atoi(code); parseErr == nil && len(code) == 3 {
				reply = &textproto.Error{Code: number, Msg: reason}
			}
		}
	}
	if reply != nil && reply.Code >= 400 && reply.Code < 600 {
		switch reply.Code {
		case 535:
			return "SMTP 535 认证失败，请检查发信账号和授权码", true
		case 550:
			// A bare 550 may be a quota or policy rejection. Stop only for
			// an explicit invalid recipient address, domain, syntax or moved mailbox.
			status, _, _ := strings.Cut(reply.Msg, " ")
			switch status {
			case "5.1.1", "5.1.2", "5.1.3", "5.1.6":
				return "SMTP 550 邮件被拒，请检查收件地址和邮件服务器策略", true
			}
		}
		return fmt.Sprintf("邮件服务器拒绝投递（SMTP %d）", reply.Code), false
	}
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var networkErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return "SMTP 服务器 DNS 解析失败", false
	case errors.As(err, &certErr):
		return "SMTP 服务器 TLS 证书验证失败", false
	case errors.As(err, &networkErr):
		if networkErr.Timeout() {
			return "SMTP 服务器连接超时", false
		}
		return "SMTP 网络连接失败", false
	default:
		return "邮件发送失败，请检查 SMTP 配置和收件地址", false
	}
}
