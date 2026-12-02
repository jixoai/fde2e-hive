package systemmail

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRenderMessageMultipartAndCRLF(t *testing.T) {
	data := renderMessage("Hive <noreply@fde2e.com>", "alice@fde2e.com", "Hive 登录验证码", "line1\nline2", "<p>hi</p>", "<id@fde2e.com>")
	if strings.Contains(data, "\n") && !strings.Contains(data, "\r\n") {
		t.Fatal("message has bare LF line endings")
	}
	if strings.Contains(strings.ReplaceAll(data, "\r\n", ""), "\n") {
		t.Fatal("message contains a bare LF")
	}
	if !strings.Contains(data, "multipart/alternative") {
		t.Error("HTML message is not multipart/alternative")
	}
	if !strings.Contains(strings.ToLower(data), "subject: =?utf-8?") {
		t.Errorf("subject is not MIME encoded: %s", data)
	}
	if !strings.Contains(data, "<id@fde2e.com>") {
		t.Error("Message-ID header missing")
	}
}

func TestSanitizeHeaderRejectsInjection(t *testing.T) {
	if _, err := sanitizeHeader("hello\r\nBcc: evil@example.com"); err == nil {
		t.Fatal("CRLF header injection was accepted")
	}
	if _, _, err := parseAddress("alice@fde2e.com\nBcc: evil@example.com"); err == nil {
		t.Fatal("CRLF recipient was accepted")
	}
}

func TestSMTPMailerDelivers(t *testing.T) {
	server := newFakeSMTPServer(t)
	defer server.close()

	mailer := NewSMTP(Config{
		Addr:     server.addr,
		From:     "noreply@fde2e.com",
		Security: "none",
		Timeout:  5 * time.Second,
	})
	messageID, err := mailer.Send(context.Background(), Message{
		To:      "hiveowner@fde2e.com",
		Subject: "Hive 登录验证码",
		Text:    "你的验证码是 123456\n10 分钟内有效。",
		HTML:    "<p>123456</p>",
	})
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if !strings.Contains(messageID, "@fde2e.com>") {
		t.Errorf("messageID = %q", messageID)
	}

	server.wait(t)
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.from != "noreply@fde2e.com" {
		t.Errorf("MAIL FROM = %q", server.from)
	}
	if server.to != "hiveowner@fde2e.com" {
		t.Errorf("RCPT TO = %q", server.to)
	}
	if !strings.Contains(server.data, "123456") {
		t.Error("delivered body is missing the code")
	}
	if !strings.Contains(strings.ToLower(server.data), "subject: =?utf-8?") {
		t.Error("delivered subject is not MIME encoded")
	}
	if strings.Contains(server.data, "Bcc:") {
		t.Error("unexpected header injection")
	}
}

func TestSMTPMailerRejectsInvalidRecipient(t *testing.T) {
	mailer := NewSMTP(Config{Addr: "127.0.0.1:1", From: "noreply@fde2e.com", Security: "none"})
	if _, err := mailer.Send(context.Background(), Message{To: "bad\r\nBcc: x@y", Subject: "x"}); err == nil {
		t.Fatal("invalid recipient was accepted")
	}
}

// fakeSMTPServer is a minimal RFC 5321 server sufficient for one message.
type fakeSMTPServer struct {
	ln   net.Listener
	addr string

	mu   sync.Mutex
	from string
	to   string
	data string
	done chan struct{}
}

func newFakeSMTPServer(t *testing.T) *fakeSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &fakeSMTPServer{ln: ln, addr: ln.Addr().String(), done: make(chan struct{})}
	go s.serve()
	return s
}

func (s *fakeSMTPServer) close() { _ = s.ln.Close() }

func (s *fakeSMTPServer) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("fake SMTP server did not finish")
	}
}

func (s *fakeSMTPServer) serve() {
	defer close(s.done)
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	reply := func(line string) {
		_, _ = writer.WriteString(line + "\r\n")
		_ = writer.Flush()
	}
	reply("220 fake ESMTP")

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			reply("250-fake")
			reply("250 SIZE 10485760")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			s.mu.Lock()
			s.from = strings.Trim(strings.TrimSpace(line[len("MAIL FROM:"):]), "<>")
			s.mu.Unlock()
			reply("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			s.mu.Lock()
			s.to = strings.Trim(strings.TrimSpace(line[len("RCPT TO:"):]), "<>")
			s.mu.Unlock()
			reply("250 OK")
		case upper == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			var body strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if dataLine == ".\r\n" {
					break
				}
				if strings.HasPrefix(dataLine, "..") {
					dataLine = dataLine[1:]
				}
				body.WriteString(dataLine)
			}
			s.mu.Lock()
			s.data = body.String()
			s.mu.Unlock()
			reply("250 Queued")
		case upper == "QUIT":
			reply("221 Bye")
			return
		case upper == "RSET":
			reply("250 OK")
		default:
			reply(fmt.Sprintf("250 OK (%s)", line))
		}
	}
}

func TestNewSMTPDerivesFQDNEHLO(t *testing.T) {
	mailer := NewSMTP(Config{From: "Hive <noreply@fde2e.com>"})
	if mailer.cfg.HelloName != "mail.fde2e.com" {
		t.Fatalf("HelloName = %q, want mail.fde2e.com", mailer.cfg.HelloName)
	}
	custom := NewSMTP(Config{From: "noreply@fde2e.com", HelloName: "mx.example.com"})
	if custom.cfg.HelloName != "mx.example.com" {
		t.Fatalf("explicit HelloName = %q", custom.cfg.HelloName)
	}
}
