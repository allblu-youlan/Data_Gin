package email

import (
	"context"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

type smtpFixture struct {
	port    int
	atStage chan struct{}
	closed  chan struct{}
}

// All stages run on one loopback connection. A stalled stage waits for the
// client to close the actual socket, so returning early in another goroutine
// cannot satisfy the cancellation tests.
func smtpTestServer(t *testing.T, stage string, response string) smtpFixture {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	fixture := smtpFixture{listener.Addr().(*net.TCPAddr).Port, make(chan struct{}), make(chan struct{})}
	go func() {
		defer close(fixture.closed)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		wire := textproto.NewConn(conn)
		answer := func(at, normal string) bool {
			if at == stage {
				close(fixture.atStage)
				switch response {
				case "drop":
					return false
				case "stall":
					if _, err := wire.ReadLine(); err == nil || errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("expected peer close at %s, got %v", at, err)
					}
					return false
				default:
					normal = response
				}
			}
			return wire.PrintfLine("%s", normal) == nil
		}
		if !answer("greeting", "220 test") {
			return
		}
		for {
			line, err := wire.ReadLine()
			if err != nil {
				return
			}
			switch {
			case strings.HasPrefix(line, "EHLO "):
				wire.PrintfLine("250-test")
				wire.PrintfLine("250 AUTH PLAIN")
			case strings.HasPrefix(line, "AUTH "):
				if !answer("auth", "235 ok") {
					return
				}
			case strings.HasPrefix(line, "MAIL FROM:"):
				if !answer("mail", "250 ok") {
					return
				}
			case strings.HasPrefix(line, "RCPT TO:"):
				if !answer("rcpt", "250 ok") {
					return
				}
			case line == "DATA":
				if !answer("data", "354 send") {
					return
				}
				if _, err := io.Copy(io.Discard, wire.DotReader()); err != nil {
					return
				}
				if !answer("final", "250 accepted") {
					return
				}
			case line == "QUIT":
				answer("quit", "221 bye")
				return
			default:
				wire.PrintfLine("500 unsupported")
			}
		}
	}()
	return fixture
}

func TestSMTPCancellationClosesConnectionAtCurrentStage(t *testing.T) {
	for _, tc := range []struct {
		at, stage         string
		unknown, accepted bool
	}{
		{"greeting", "smtp_connect", false, false}, {"auth", "smtp_connect", false, false},
		{"data", "smtp_send", false, false}, {"final", "smtp_send", true, false}, {"quit", "", false, true},
	} {
		t.Run(tc.at, func(t *testing.T) {
			server := smtpTestServer(t, tc.at, "stall")
			driver := &SMTP{&MailInfo{Host: "127.0.0.1", Port: server.port, FromAddress: "from@example.test", Username: "user", Password: "secret"}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- driver.SendContext(ctx, []string{"reader@example.test"}, "subject", "body") }()
			select {
			case <-server.atStage:
			case <-time.After(2 * time.Second):
				t.Fatal("did not reach", tc.at)
			}
			cancel()
			select {
			case err := <-result:
				if tc.accepted {
					if err != nil {
						t.Fatalf("accepted DATA retried after QUIT failure: %v", err)
					}
				} else {
					var smtpErr *SMTPError
					if !errors.Is(err, context.Canceled) || !errors.As(err, &smtpErr) || smtpErr.Stage != tc.stage || smtpErr.Unknown != tc.unknown {
						t.Fatalf("wrong cancellation outcome: %#v", err)
					}
				}
			case <-time.After(time.Second):
				t.Fatal("send ignored cancellation")
			}
			select {
			case <-server.closed:
			case <-time.After(time.Second):
				t.Fatal("client socket still open")
			}
		})
	}
}

func TestSMTPFinalResponseDeterminesAcceptance(t *testing.T) {
	for _, tc := range []struct {
		response          string
		code              int
		unknown, accepted bool
	}{
		{"250 accepted", 250, false, true}, {"221 closing", 221, true, false}, {"451 private-recipient@example.test", 451, false, false}, {"550 private-recipient@example.test", 550, false, false}, {"drop", 0, true, false}, {"broken reply", 0, true, false},
	} {
		t.Run(tc.response, func(t *testing.T) {
			server := smtpTestServer(t, "final", tc.response)
			driver := &SMTP{&MailInfo{Host: "127.0.0.1", Port: server.port, FromAddress: "from@example.test"}}
			err := driver.SendContext(t.Context(), []string{"reader@example.test"}, "subject", "body")
			if tc.accepted {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var smtpErr *SMTPError
			if !errors.As(err, &smtpErr) || smtpErr.Unknown != tc.unknown || smtpErr.Stage != "smtp_send" || strings.Contains(err.Error(), "private-recipient") {
				t.Fatalf("unsafe or incorrectly classified error: %v", err)
			}
			if tc.code > 0 {
				var reply *textproto.Error
				if !errors.As(err, &reply) || reply.Code != tc.code {
					t.Fatalf("lost reply code: %v", err)
				}
			}
		})
	}
}

func TestSMTPSendHonorsEntireExchangeDeadline(t *testing.T) {
	server := smtpTestServer(t, "final", "stall")
	driver := &SMTP{&MailInfo{Host: "127.0.0.1", Port: server.port, FromAddress: "from@example.test"}}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	err := driver.SendContext(ctx, []string{"reader@example.test"}, "subject", "body")
	var smtpErr *SMTPError
	if !errors.As(err, &smtpErr) || !smtpErr.Unknown {
		t.Fatalf("waiting for final reply: %v", err)
	}
	select {
	case <-server.closed:
	case <-time.After(time.Second):
		t.Fatal("deadline left connection open")
	}
}
