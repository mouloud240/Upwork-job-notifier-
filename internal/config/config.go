package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultPollInterval = 300
	minPollInterval     = 2
	maxPollInterval     = 3600
)

type Config struct {
	PollIntervalSeconds int       `yaml:"poll_interval_seconds"`
	Upwork              Upwork    `yaml:"upwork"`
	Rules               []Rule    `yaml:"rules"`
	Notifiers           Notifiers `yaml:"notifiers"`
}

type Upwork struct {
	ClientID     string `yaml:"client_id"`
	ClientSecret string `yaml:"client_secret"`
	RefreshToken string `yaml:"refresh_token"`
	SearchQuery  string `yaml:"search_query"`
	MCPServerURL string `yaml:"mcp_server_url"`
}

type Rule struct {
	Name            string   `yaml:"name"`
	Keywords        []string `yaml:"keywords"`
	ExcludeKeywords []string `yaml:"exclude_keywords"`
	MaxAge          string   `yaml:"max_age"`
	MaxProposals    *int     `yaml:"max_proposals"`
	NotifierNames   []string `yaml:"notifiers"`
}

type Notifiers struct {
	Email    *EmailConfig    `yaml:"email"`
	Telegram *TelegramConfig `yaml:"telegram"`
}

type EmailConfig struct {
	SMTPHost string `yaml:"smtp_host"`
	SMTPPort int    `yaml:"smtp_port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
	To       string `yaml:"to"`
}

type TelegramConfig struct {
	BotToken string `yaml:"bot_token"`
	ChatID   string `yaml:"chat_id"`
}

type Manager struct {
	cfg    atomic.Pointer[Config]
	logger *slog.Logger
}

func NewManager(logger *slog.Logger) *Manager {
	return &Manager{logger: logger}
}

func (m *Manager) Load(path string) error {
	cfg, err := ParseFile(path)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	m.checkPermissions(path)
	m.cfg.Store(cfg)
	if m.logger != nil {
		m.logger.Info("config loaded",
			"interval", cfg.PollIntervalSeconds,
			"rules", len(cfg.Rules),
		)
	}
	return nil
}

func (m *Manager) LoadRaw(cfg Config) error {
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}
	m.cfg.Store(&cfg)
	return nil
}

func (m *Manager) Reload(path string) error {
	cfg, err := ParseFile(path)
	if err != nil {
		if m.logger != nil {
			m.logger.Error("config reload failed, keeping previous config", "error", err)
		}
		return err
	}

	m.cfg.Store(cfg)
	if m.logger != nil {
		m.logger.Info("config reloaded",
			"interval", cfg.PollIntervalSeconds,
			"rules", len(cfg.Rules),
		)
	}
	return nil
}

func (m *Manager) Get() *Config {
	return m.cfg.Load()
}

func (m *Manager) checkPermissions(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.Mode().Perm()&0077 != 0 {
		if m.logger != nil {
			m.logger.Warn("config file permissions are too open, consider using 0600",
				"path", path,
				"perms", fmt.Sprintf("%04o", info.Mode().Perm()),
			)
		}
	}
}

func ParseFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	cfg.applyDefaults()
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.PollIntervalSeconds <= 0 {
		c.PollIntervalSeconds = defaultPollInterval
	}
	if c.PollIntervalSeconds < minPollInterval {
		c.PollIntervalSeconds = minPollInterval
	}
	if c.PollIntervalSeconds > maxPollInterval {
		c.PollIntervalSeconds = maxPollInterval
	}
	if c.Upwork.MCPServerURL == "" {
		c.Upwork.MCPServerURL = "https://mcp.upwork.com/mcp"
	}
}

func (c *Config) Validate() error {
	var errs []error

	if c.Upwork.ClientID == "" {
		errs = append(errs, errors.New("upwork.client_id is required"))
	}
	if c.Upwork.ClientSecret == "" {
		errs = append(errs, errors.New("upwork.client_secret is required"))
	}

	if len(c.Rules) == 0 {
		errs = append(errs, errors.New("at least one rule is required"))
	}

	for i, rule := range c.Rules {
		prefix := fmt.Sprintf("rules[%d]", i)
		if rule.Name == "" {
			errs = append(errs, fmt.Errorf("%s: name is required", prefix))
		}
		if len(rule.Keywords) == 0 {
			errs = append(errs, fmt.Errorf("%s (%q): at least one keyword is required", prefix, rule.Name))
		}
		if len(rule.NotifierNames) == 0 {
			errs = append(errs, fmt.Errorf("%s (%q): at least one notifier is required", prefix, rule.Name))
		}
		if rule.MaxAge != "" {
			if _, err := time.ParseDuration(rule.MaxAge); err != nil {
				errs = append(errs, fmt.Errorf("%s (%q): max_age %q is not a valid duration: %w", prefix, rule.Name, rule.MaxAge, err))
			}
		}
		if rule.MaxProposals != nil && *rule.MaxProposals < 0 {
			errs = append(errs, fmt.Errorf("%s (%q): max_proposals must be >= 0", prefix, rule.Name))
		}

		for _, n := range rule.NotifierNames {
			switch n {
			case "email":
				if c.Notifiers.Email == nil {
					errs = append(errs, fmt.Errorf("%s (%q): references 'email' notifier but email config is missing", prefix, rule.Name))
				}
			case "telegram":
				if c.Notifiers.Telegram == nil {
					errs = append(errs, fmt.Errorf("%s (%q): references 'telegram' notifier but telegram config is missing", prefix, rule.Name))
				}
			default:
				errs = append(errs, fmt.Errorf("%s (%q): unknown notifier %q", prefix, rule.Name, n))
			}
		}
	}

	if c.Notifiers.Email != nil {
		e := c.Notifiers.Email
		if e.SMTPHost == "" {
			errs = append(errs, errors.New("notifiers.email.smtp_host is required"))
		}
		if e.SMTPPort <= 0 {
			errs = append(errs, errors.New("notifiers.email.smtp_port is required"))
		}
		if e.Username == "" {
			errs = append(errs, errors.New("notifiers.email.username is required"))
		}
		if e.Password == "" {
			errs = append(errs, errors.New("notifiers.email.password is required"))
		}
		if e.From == "" {
			errs = append(errs, errors.New("notifiers.email.from is required"))
		}
		if e.To == "" {
			errs = append(errs, errors.New("notifiers.email.to is required"))
		}
	}

	if c.Notifiers.Telegram != nil {
		t := c.Notifiers.Telegram
		if t.BotToken == "" {
			errs = append(errs, errors.New("notifiers.telegram.bot_token is required"))
		}
		if t.ChatID == "" {
			errs = append(errs, errors.New("notifiers.telegram.chat_id is required"))
		}
	}

	return errors.Join(errs...)
}
