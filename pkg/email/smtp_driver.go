package email

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/gomail.v2"
)

type SMTP struct{ *MailInfo }

type smtpConnectedKey struct{}

// WithSMTPConnected registers a timing hook invoked synchronously after the
// greeting, TLS and authentication, before the envelope or DATA is written.
func WithSMTPConnected(ctx context.Context, fn func()) context.Context {
	return context.WithValue(ctx, smtpConnectedKey{}, fn)
}

// SMTPError preserves the protocol or network cause for classification without
// exposing server text, addresses or credentials in its printable message.
type SMTPError struct {
	Stage   string
	Unknown bool
	Elapsed time.Duration
	cause   error
}

func (e *SMTPError) Error() string {
	var reply *textproto.Error
	if errors.As(e.cause, &reply) {
		return fmt.Sprintf("%s: SMTP %d", e.Stage, reply.Code)
	}
	return e.Stage + ": SMTP operation failed"
}
func (e *SMTPError) Unwrap() error { return e.cause }

func (s *SMTP) Send(to []string, subject, body string) error {
	return s.SendContext(context.Background(), to, subject, body)
}

func (s *SMTP) SendContext(ctx context.Context, to []string, subject, body string) error {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stage := "smtp_connect"
	started := time.Now()
	fail := func(err error, unknown bool) error {
		if ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		return &SMTPError{Stage: stage, Unknown: unknown, Elapsed: time.Since(started), cause: err}
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if err != nil {
		return fail(err, false)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return fail(err, false)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	client, err := s.smtpClient(conn)
	if err != nil {
		return fail(err, false)
	}

	if connected, ok := ctx.Value(smtpConnectedKey{}).(func()); ok && connected != nil {
		connected()
	}
	stage = "smtp_send"
	started = time.Now()
	message := gomail.NewMessage()
	message.SetAddressHeader("From", s.FromAddress, s.FromName)
	message.SetHeader("To", slices.Clone(to)...)
	message.SetHeader("Subject", subject)
	message.SetBody("text/html", body)
	from, err := mail.ParseAddress(message.GetHeader("From")[0])
	if err != nil {
		return fail(err, false)
	}
	if err := client.Mail(from.Address); err != nil {
		return fail(err, false)
	}
	sentTo := make(map[string]bool, len(to))
	for _, addr := range to {
		rcpt, err := mail.ParseAddress(addr)
		if err != nil {
			return fail(err, false)
		}
		if !sentTo[rcpt.Address] {
			if err := client.Rcpt(rcpt.Address); err != nil {
				return fail(err, false)
			}
			sentTo[rcpt.Address] = true
		}
	}
	unknown, err := sendSMTPData(client, message)
	if err != nil {
		return fail(err, unknown)
	}
	// Acceptance is the final DATA reply. QUIT cannot retract the message.
	_ = client.Quit()
	return nil
}

func (s *SMTP) smtpClient(conn net.Conn) (*smtp.Client, error) {
	config := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12}
	if s.Port == 465 {
		conn = tls.Client(conn, config)
	}
	client, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		return nil, err
	}
	if err := client.Hello("localhost"); err != nil {
		return nil, err
	}
	if ok, _ := client.Extension("STARTTLS"); ok && s.Port != 465 {
		if err := client.StartTLS(config); err != nil {
			return nil, err
		}
	}
	if ok, mechanisms := client.Extension("AUTH"); ok && s.Username != "" {
		offered := strings.Fields(mechanisms)
		var auth smtp.Auth
		switch {
		case slices.Contains(offered, "CRAM-MD5"):
			auth = smtp.CRAMMD5Auth(s.Username, s.Password)
		case slices.Contains(offered, "LOGIN") && !slices.Contains(offered, "PLAIN"):
			auth = smtpLogin{s.Username, s.Password, s.Host}
		default:
			auth = smtp.PlainAuth("", s.Username, s.Password, s.Host)
		}
		if err := client.Auth(auth); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// Use the client's text protocol for DATA to observe both the terminator write
// and its reply. net/smtp's dataCloser discards the DotWriter.Close error.
func sendSMTPData(client *smtp.Client, message *gomail.Message) (bool, error) {
	if err := client.Text.PrintfLine("DATA"); err != nil {
		return false, err
	}
	if _, _, err := client.Text.ReadResponse(354); err != nil {
		return false, err
	}
	writer := client.Text.DotWriter()
	if _, err := message.WriteTo(writer); err != nil {
		return false, err
	}
	if err := writer.Close(); err != nil {
		return true, err
	}
	code, _, err := client.Text.ReadResponse(250)
	if err == nil {
		return false, nil
	}
	// A well-formed final negative response explicitly rejects the message.
	var reply *textproto.Error
	rejected := errors.As(err, &reply) && code >= 400 && code < 600
	return !rejected, err
}

type smtpLogin struct{ username, password, host string }

func (a smtpLogin) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server.Name != a.host || (!server.TLS && !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, server.Name)) {
		return "", nil, errors.New("SMTP LOGIN requires a verified connection")
	}
	return "LOGIN", nil, nil
}
func (a smtpLogin) Next(challenge []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(string(challenge)) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	default:
		return nil, errors.New("unexpected SMTP LOGIN challenge")
	}
}
