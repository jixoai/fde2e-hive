// Package systemmail sends Hive system mail (login codes, password resets).
//
// Production delivery goes through the local Stalwart MTA (SMTP), so a
// noreply@<mail-domain> message to a local mailbox never leaves the host and
// never waits for an external relay. The Mailer interface keeps HTTP tests
// deterministic: they inject a fake and assert on the delivered message.
//
// Security invariants:
//   - the verification code is only in the message body, never in logs;
//   - To/From/Subject are validated against header injection (CR/LF);
//   - Send returns the generated Message-ID so callers can log delivery
//     status without logging the code.
package systemmail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// Message is one plain-text/HTML system mail. HTML is optional.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// Mailer delivers system mail and returns the generated Message-ID.
type Mailer interface {
	Send(ctx context.Context, msg Message) (messageID string, err error)
}

// Config controls the SMTP adapter. Security is one of:
//
//	none      plain SMTP (typical for the Stalwart MTA port 25 on the compose network)
//	starttls  require STARTTLS before AUTH
//	implicit  implicit TLS (SMTPS, typically port 465)
type Config struct {
	Addr     string // host:port
	From     string // envelope + header sender, e.g. noreply@fde2e.com
	Username string // optional SMTP AUTH user
	Password string // optional SMTP AUTH password
	Security string // none|starttls|implicit (default none)
	// HelloName is the EHLO/HELO domain. Stalwart rejects a hostname without a
	// dot ("Invalid EHLO domain"), so production must send a FQDN.
	HelloName string
	Timeout   time.Duration
}

// SMTPMailer is the production Mailer.
type SMTPMailer struct {
	cfg Config
}

// NewSMTP builds an SMTP mailer. Callers should only construct it when Addr
// and From are configured; a disabled service is represented by a nil Mailer.
func NewSMTP(cfg Config) *SMTPMailer {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	cfg.Security = strings.ToLower(strings.TrimSpace(cfg.Security))
	if cfg.Security == "" {
		cfg.Security = "none"
	}
	if strings.TrimSpace(cfg.HelloName) == "" {
		if parsed, err := mail.ParseAddress(strings.TrimSpace(cfg.From)); err == nil {
			if at := strings.LastIndex(parsed.Address, "@"); at > 0 {
				cfg.HelloName = "mail." + parsed.Address[at+1:]
			}
		}
	}
	return &SMTPMailer{cfg: cfg}
}

// Send renders and delivers one message. The returned Message-ID is generated
// before dialing so failure logs still identify the attempt.
func (m *SMTPMailer) Send(ctx context.Context, msg Message) (string, error) {
	fromAddr, fromHeader, err := parseAddress(m.cfg.From)
	if err != nil {
		return "", fmt.Errorf("systemmail: invalid from address: %w", err)
	}
	toAddr, toHeader, err := parseAddress(msg.To)
	if err != nil {
		return "", fmt.Errorf("systemmail: invalid recipient: %w", err)
	}
	subject, err := sanitizeHeader(msg.Subject)
	if err != nil {
		return "", fmt.Errorf("systemmail: invalid subject: %w", err)
	}

	messageID := newMessageID(fromAddr)
	data := renderMessage(fromHeader, toHeader, subject, msg.Text, msg.HTML, messageID)

	client, err := m.dial(ctx)
	if err != nil {
		return messageID, err
	}
	defer func() { _ = client.Close() }()

	if err := client.Mail(fromAddr); err != nil {
		return messageID, fmt.Errorf("systemmail: MAIL FROM: %w", err)
	}
	if err := client.Rcpt(toAddr); err != nil {
		return messageID, fmt.Errorf("systemmail: RCPT TO: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return messageID, fmt.Errorf("systemmail: DATA: %w", err)
	}
	if _, err := writer.Write([]byte(data)); err != nil {
		_ = writer.Close()
		return messageID, fmt.Errorf("systemmail: write body: %w", err)
	}
	if err := writer.Close(); err != nil {
		return messageID, fmt.Errorf("systemmail: finish DATA: %w", err)
	}
	if err := client.Quit(); err != nil {
		// Delivery already succeeded at DATA; a failed QUIT is not a mail failure.
		return messageID, nil
	}
	return messageID, nil
}

func (m *SMTPMailer) dial(ctx context.Context) (*smtp.Client, error) {
	host, _, err := net.SplitHostPort(m.cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("systemmail: invalid SMTP address %q: %w", m.cfg.Addr, err)
	}
	dialer := &net.Dialer{Timeout: m.cfg.Timeout}
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	var conn net.Conn
	switch m.cfg.Security {
	case "implicit":
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", m.cfg.Addr)
	default:
		conn, err = dialer.DialContext(ctx, "tcp", m.cfg.Addr)
	}
	if err != nil {
		return nil, fmt.Errorf("systemmail: dial %s: %w", m.cfg.Addr, err)
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("systemmail: smtp handshake: %w", err)
	}
	if m.cfg.HelloName != "" {
		if err := client.Hello(m.cfg.HelloName); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("systemmail: EHLO %s: %w", m.cfg.HelloName, err)
		}
	}

	if m.cfg.Security == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			_ = client.Close()
			return nil, fmt.Errorf("systemmail: server %s does not offer STARTTLS", m.cfg.Addr)
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("systemmail: STARTTLS: %w", err)
		}
	}
	if m.cfg.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, host)); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("systemmail: AUTH: %w", err)
		}
	}
	return client, nil
}

func parseAddress(raw string) (address, header string, err error) {
	if _, err := sanitizeHeader(raw); err != nil {
		return "", "", err
	}
	parsed, err := mail.ParseAddress(strings.TrimSpace(raw))
	if err != nil {
		return "", "", err
	}
	return parsed.Address, parsed.String(), nil
}

// sanitizeHeader rejects CR/LF so message content cannot inject headers.
func sanitizeHeader(raw string) (string, error) {
	if strings.ContainsAny(raw, "\r\n") {
		return "", fmt.Errorf("header contains CR/LF")
	}
	return strings.TrimSpace(raw), nil
}

func newMessageID(fromAddr string) string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		// rand.Read never fails on supported platforms; keep a deterministic
		// fallback shape rather than returning an empty header.
		return fmt.Sprintf("<%d@hive>", time.Now().UnixNano())
	}
	domain := "hive.local"
	if at := strings.LastIndex(fromAddr, "@"); at >= 0 && at+1 < len(fromAddr) {
		domain = fromAddr[at+1:]
	}
	return "<" + hex.EncodeToString(buf) + "@" + domain + ">"
}

func renderMessage(fromHeader, toHeader, subject, text, html, messageID string) string {
	boundary := "hive-" + boundaryToken(strings.Trim(messageID, "<>"))
	headers := []string{
		"From: " + fromHeader,
		"To: " + toHeader,
		"Subject: " + mime.QEncoding.Encode("UTF-8", subject),
		"Date: " + time.Now().Format(time.RFC1123Z),
		"Message-ID: " + messageID,
		"MIME-Version: 1.0",
	}

	text = crlf(text)
	var body string
	if strings.TrimSpace(html) == "" {
		headers = append(headers, "Content-Type: text/plain; charset=UTF-8")
		body = text
	} else {
		headers = append(headers, `Content-Type: multipart/alternative; boundary="`+boundary+`"`)
		body = strings.Join([]string{
			"--" + boundary,
			"Content-Type: text/plain; charset=UTF-8",
			"",
			text,
			"--" + boundary,
			"Content-Type: text/html; charset=UTF-8",
			"",
			crlf(html),
			"--" + boundary + "--",
			"",
		}, "\r\n")
	}
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + body
}

// boundaryToken keeps only characters valid in a MIME boundary (the generated
// Message-ID contains '@' and dots, which are safer replaced).
func boundaryToken(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return '-'
	}, s)
}

// crlf normalizes every line break to CRLF (SMTP requires it and a bare LF can
// be interpreted differently by MTA software).
func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}
