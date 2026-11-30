package email

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestSMTPStartTLSVerifiesServerCertificate(t *testing.T) {
	certificateServer := httptest.NewTLSServer(nil)
	defer certificateServer.Close()

	for _, encryption := range []string{"tls", "ssl"} {
		t.Run(encryption, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			go func() {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				smtp := textproto.NewConn(conn)
				smtp.PrintfLine("220 localhost ESMTP")
				if line, _ := smtp.ReadLine(); !strings.HasPrefix(line, "EHLO ") {
					return
				}
				smtp.PrintfLine("250-localhost")
				smtp.PrintfLine("250 STARTTLS")
				if line, _ := smtp.ReadLine(); line != "STARTTLS" {
					return
				}
				smtp.PrintfLine("220 Ready to start TLS")
				tls.Server(conn, certificateServer.TLS).Handshake()
			}()

			driver := SMTP{&MailInfo{
				Host:        "127.0.0.1",
				Port:        listener.Addr().(*net.TCPAddr).Port,
				Encryption:  encryption,
				FromAddress: "sender@example.org",
			}}
			err = driver.Send([]string{"reader@example.org"}, "test", "test")
			var certErr *tls.CertificateVerificationError
			if !errors.As(err, &certErr) {
				t.Fatalf("expected rejection of untrusted server certificate, got %v", err)
			}
		})
	}
}
