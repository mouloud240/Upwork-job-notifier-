package notifier

import (
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

type EmailNotifier struct {
	cfg    *config.EmailConfig
	logger *slog.Logger
}

func NewEmailNotifier(cfg *config.EmailConfig, logger *slog.Logger) *EmailNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &EmailNotifier{cfg: cfg, logger: logger}
}

func (n *EmailNotifier) Name() string {
	return "email"
}

func (n *EmailNotifier) Notify(ctx context.Context, job model.Job) error {
	body := n.buildEmailBody(job)
	return n.sendWithRetry(ctx, body)
}

func (n *EmailNotifier) buildEmailBody(job model.Job) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Subject: [Upwork] %s\r\n", job.Title))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(fmt.Sprintf("Title: %s\n", job.Title))
	b.WriteString(fmt.Sprintf("URL: %s\n", job.URL))
	b.WriteString(fmt.Sprintf("Posted: %s\n", job.PostedAt.Format(time.RFC3339)))

	if job.ProposalCount >= 0 {
		b.WriteString(fmt.Sprintf("Proposals: %d\n", job.ProposalCount))
	}

	if len(job.MatchedKeywords) > 0 {
		b.WriteString(fmt.Sprintf("Matched Keywords: %s\n", strings.Join(job.MatchedKeywords, ", ")))
	}

	b.WriteString("\n")
	if len(job.Description) > 500 {
		b.WriteString(job.Description[:500] + "...\n")
	} else {
		b.WriteString(job.Description + "\n")
	}

	return b.String()
}

func (n *EmailNotifier) sendWithRetry(ctx context.Context, body string) error {
	addr := fmt.Sprintf("%s:%d", n.cfg.SMTPHost, n.cfg.SMTPPort)
	auth := smtp.PlainAuth("", n.cfg.Username, n.cfg.Password, n.cfg.SMTPHost)

	retries := 0
	backoffs := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}

	for {
		select {
		case <-ctx.Done():
			n.logger.Error("email notify canceled", "error", ctx.Err())
			return nil
		default:
		}

		err := smtp.SendMail(addr, auth, n.cfg.From, []string{n.cfg.To}, []byte(body))
		if err == nil {
			n.logger.Info("email sent", "to", n.cfg.To, "job", jobTitleFromBody(body))
			return nil
		}

		if retries >= len(backoffs) {
			n.logger.Error("email send failed after retries", "error", err, "retries", retries)
			return nil
		}

		n.logger.Warn("email send failed, retrying", "error", err, "retry", retries+1)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoffs[retries]):
		}
		retries++
	}
}

func jobTitleFromBody(body string) string {
	lines := strings.SplitN(body, "\n", 2)
	if len(lines) == 0 {
		return "unknown"
	}
	line := strings.TrimPrefix(lines[0], "Title: ")
	return strings.TrimSpace(line)
}
