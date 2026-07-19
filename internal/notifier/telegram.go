package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mouloud/upwork-tracker/internal/config"
	"github.com/mouloud/upwork-tracker/internal/model"
)

type TelegramNotifier struct {
	cfg     *config.TelegramConfig
	client  *http.Client
	baseURL string
	logger  *slog.Logger
}

func NewTelegramNotifier(cfg *config.TelegramConfig, logger *slog.Logger) *TelegramNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramNotifier{
		cfg:     cfg,
		client:  &http.Client{Timeout: 30 * time.Second},
		baseURL: "https://api.telegram.org",
		logger:  logger,
	}
}

func NewTelegramNotifierWithClient(cfg *config.TelegramConfig, client *http.Client, logger *slog.Logger) *TelegramNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramNotifier{
		cfg:     cfg,
		client:  client,
		baseURL: "https://api.telegram.org",
		logger:  logger,
	}
}

func NewTelegramNotifierWithClientAndBase(cfg *config.TelegramConfig, client *http.Client, baseURL string, logger *slog.Logger) *TelegramNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &TelegramNotifier{
		cfg:     cfg,
		client:  client,
		baseURL: baseURL,
		logger:  logger,
	}
}

func (n *TelegramNotifier) Name() string {
	return "telegram"
}

func (n *TelegramNotifier) Notify(ctx context.Context, job model.Job) error {
	return n.sendWithRetry(ctx, job)
}

func (n *TelegramNotifier) buildMessage(job model.Job) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("*%s*\n\n", escapeMarkdown(job.Title)))
	b.WriteString(fmt.Sprintf("[Open on Upwork](%s)\n", job.URL))

	if job.ProposalCount >= 0 {
		b.WriteString(fmt.Sprintf("Proposals: %d\n", job.ProposalCount))
	}

	b.WriteString(fmt.Sprintf("Posted: %s\n", job.PostedAt.Format(time.RFC3339)))

	if len(job.MatchedKeywords) > 0 {
		b.WriteString(fmt.Sprintf("Keywords: `%s`\n", strings.Join(job.MatchedKeywords, "`, `")))
	}

	b.WriteString("\n")
	desc := strings.TrimSpace(job.Description)
	if len(desc) > 300 {
		desc = desc[:300] + "..."
	}
	b.WriteString(escapeMarkdown(desc))

	return b.String()
}

func escapeMarkdown(s string) string {
	replacer := strings.NewReplacer(
		"_", "\\_",
		"*", "\\*",
		"[", "\\[",
		"]", "\\]",
		"(", "\\(",
		")", "\\)",
		"~", "\\~",
		"`", "\\`",
		">", "\\>",
		"#", "\\#",
		"+", "\\+",
		"-", "\\-",
		"=", "\\=",
		"|", "\\|",
		"{", "\\{",
		"}", "\\}",
		".", "\\.",
		"!", "\\!",
	)
	return replacer.Replace(s)
}

func (n *TelegramNotifier) sendWithRetry(ctx context.Context, job model.Job) error {
	body := n.buildMessage(job)
	payload := map[string]string{
		"chat_id":    n.cfg.ChatID,
		"text":       body,
		"parse_mode": "MarkdownV2",
	}

	data, err := json.Marshal(payload)
	if err != nil {
		n.logger.Error("telegram marshal failed", "error", err)
		return nil
	}

	url := fmt.Sprintf("%s/bot%s/sendMessage", n.baseURL, n.cfg.BotToken)

	backoffs := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}

	for attempt := 0; attempt <= len(backoffs); attempt++ {
		select {
		case <-ctx.Done():
			n.logger.Error("telegram notify canceled", "error", ctx.Err())
			return nil
		default:
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
		if err != nil {
			n.logger.Error("telegram create request failed", "error", err)
			return nil
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := n.client.Do(req)
		if err != nil {
			if attempt < len(backoffs) {
				n.logger.Warn("telegram send failed, retrying", "error", err, "attempt", attempt+1)
				select {
				case <-time.After(backoffs[attempt]):
				case <-ctx.Done():
					return nil
				}
				continue
			}
			n.logger.Error("telegram send failed after retries", "error", err)
			return nil
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			resp.Body.Close()
			n.logger.Info("telegram message sent", "chat_id", n.cfg.ChatID, "job", job.Title)
			return nil
		}

		resp.Body.Close()

		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			n.logger.Error("telegram non-retryable error", "status", resp.StatusCode)
			return nil
		}

		if attempt < len(backoffs) {
			n.logger.Warn("telegram server error, retrying", "status", resp.StatusCode, "attempt", attempt+1)
			select {
			case <-time.After(backoffs[attempt]):
			case <-ctx.Done():
				return nil
			}
			continue
		}

		n.logger.Error("telegram send failed after retries", "status", resp.StatusCode)
	}

	return nil
}
