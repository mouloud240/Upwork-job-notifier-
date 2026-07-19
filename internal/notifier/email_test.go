package notifier

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

func TestEmailNotifier_SendSuccess(t *testing.T) {
	mock := startMockSMTPServer(t, false)
	defer mock.Close()

	cfg := &config.EmailConfig{
		SMTPHost: "127.0.0.1",
		SMTPPort: mock.port,
		Username: "user",
		Password: "pass",
		From:     "from@example.com",
		To:       "to@example.com",
	}

	n := NewEmailNotifier(cfg, nil)
	job := model.Job{
		Title:           "Go Developer",
		URL:             "https://upwork.com/jobs/123",
		Description:     "Build REST API with Go",
		PostedAt:        time.Now(),
		ProposalCount:   3,
		MatchedKeywords: []string{"go"},
	}

	err := n.Notify(context.Background(), job)
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
}

func TestEmailNotifier_RetryOnFailure(t *testing.T) {
	mock := startMockSMTPServer(t, true)
	defer mock.Close()

	cfg := &config.EmailConfig{
		SMTPHost: "127.0.0.1",
		SMTPPort: mock.port,
		Username: "user",
		Password: "pass",
		From:     "from@example.com",
		To:       "to@example.com",
	}

	n := NewEmailNotifier(cfg, nil)
	job := model.Job{Title: "Test Job", URL: "https://example.com"}

	err := n.Notify(context.Background(), job)
	if err != nil {
		t.Fatalf("Notify should return nil after retries: %v", err)
	}
}

func TestEmailNotifier_ContextCanceled(t *testing.T) {
	// Use a port we know won't connect quickly
	cfg := &config.EmailConfig{
		SMTPHost: "127.0.0.1",
		SMTPPort: 1,
		Username: "user",
		Password: "pass",
		From:     "from@example.com",
		To:       "to@example.com",
	}

	n := NewEmailNotifier(cfg, nil)
	job := model.Job{Title: "Test"}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	err := n.Notify(ctx, job)
	if err != nil {
		t.Fatalf("Notify should return nil on context cancel: %v", err)
	}
}

func TestEmailNotifier_Name(t *testing.T) {
	n := NewEmailNotifier(&config.EmailConfig{}, nil)
	if n.Name() != "email" {
		t.Errorf("expected 'email', got %q", n.Name())
	}
}

func TestEmailNotifier_BuildBody(t *testing.T) {
	n := NewEmailNotifier(&config.EmailConfig{}, nil)
	posted := time.Date(2026, 7, 15, 10, 30, 0, 0, time.UTC)

	job := model.Job{
		Title:           "Go Developer",
		URL:             "https://upwork.com/jobs/123",
		Description:     "Build REST API",
		PostedAt:        posted,
		ProposalCount:   5,
		MatchedKeywords: []string{"go", "golang"},
	}

	body := n.buildEmailBody(job)

	if !strings.Contains(body, "Title: Go Developer") {
		t.Error("body missing title")
	}
	if !strings.Contains(body, "URL: https://upwork.com/jobs/123") {
		t.Error("body missing URL")
	}
	if !strings.Contains(body, "Proposals: 5") {
		t.Error("body missing proposals")
	}
	if !strings.Contains(body, "Matched Keywords: go, golang") {
		t.Error("body missing matched keywords")
	}
	if !strings.Contains(body, "Build REST API") {
		t.Error("body missing description")
	}
}

func TestEmailNotifier_BuildBody_LongDescription(t *testing.T) {
	n := NewEmailNotifier(&config.EmailConfig{}, nil)

	longDesc := strings.Repeat("a", 800)
	job := model.Job{
		Title:       "Test",
		URL:         "https://example.com",
		Description: longDesc,
		PostedAt:    time.Now(),
	}

	body := n.buildEmailBody(job)
	if !strings.Contains(body, "...") {
		t.Error("truncated description should contain ellipsis")
	}
	if strings.Contains(body, longDesc) {
		t.Error("full long description should not appear in body")
	}
}

type mockSMTP struct {
	listener net.Listener
	port     int
	wg       sync.WaitGroup
	reject   bool
	rejectCt int
	mu       sync.Mutex
}

func startMockSMTPServer(t *testing.T, reject bool) *mockSMTP {
	t.Helper()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	m := &mockSMTP{
		listener: l,
		port:     l.Addr().(*net.TCPAddr).Port,
		reject:   reject,
	}

	m.wg.Add(1)
	go m.serve()

	return m
}

func (m *mockSMTP) serve() {
	defer m.wg.Done()
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			return
		}
		go m.handleConn(conn)
	}
}

func (m *mockSMTP) handleConn(conn net.Conn) {
	defer conn.Close()

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))

	send := func(code int, msg string) error {
		_, err := fmt.Fprintf(rw, "%d %s\r\n", code, msg)
		if err != nil {
			return err
		}
		return rw.Flush()
	}

	if err := send(220, "mock ESMTP ready"); err != nil {
		return
	}

	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)

		if strings.HasPrefix(strings.ToUpper(line), "EHLO") || strings.HasPrefix(strings.ToUpper(line), "HELO") {
			send(250, "Hello")
		} else if strings.HasPrefix(strings.ToUpper(line), "MAIL FROM") {
			send(250, "OK")
		} else if strings.HasPrefix(strings.ToUpper(line), "RCPT TO") {
			m.mu.Lock()
			m.rejectCt++
			m.mu.Unlock()
			send(250, "OK")
		} else if strings.HasPrefix(strings.ToUpper(line), "DATA") {
			if m.reject {
				send(550, "Service unavailable")
				continue
			}
			send(354, "Start mail input")
			for {
				dataLine, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				if dataLine == ".\r\n" || dataLine == ".\n" {
					break
				}
			}
			send(250, "OK - queued")
		} else if strings.HasPrefix(strings.ToUpper(line), "STARTTLS") {
			send(220, "Ready")
			tlsConfig := &tls.Config{
				Certificates: []tls.Certificate{},
				InsecureSkipVerify: true,
			}
			conn = tls.Server(conn, tlsConfig)
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		} else if strings.HasPrefix(strings.ToUpper(line), "AUTH") {
			send(235, "Authenticated")
		} else if strings.HasPrefix(strings.ToUpper(line), "QUIT") {
			send(221, "Bye")
			return
		} else {
			send(500, "Unknown command")
		}
	}
}

func (m *mockSMTP) Close() {
	m.listener.Close()
	m.wg.Wait()
}
