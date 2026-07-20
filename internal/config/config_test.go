package config

import (
	"os"
	"testing"
)

func TestParseFile_ValidConfig(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
poll_interval_seconds: 120
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go", "golang"]
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := ParseFile(path)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if cfg.PollIntervalSeconds != 120 {
		t.Errorf("expected interval 120, got %d", cfg.PollIntervalSeconds)
	}
	if len(cfg.Rules) != 1 {
		t.Errorf("expected 1 rule, got %d", len(cfg.Rules))
	}
}

func TestParseFile_MissingClientID(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
poll_interval_seconds: 120
upwork:
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for missing upwork.client_id, got nil")
	}
}

func TestParseFile_DefaultInterval(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PollIntervalSeconds != 300 {
		t.Errorf("expected default interval 300, got %d", cfg.PollIntervalSeconds)
	}
}

func TestParseFile_IntervalClamping(t *testing.T) {
	tmp := t.TempDir()

	for _, tt := range []struct {
		name     string
		input    int
		expected int
	}{
		{"below min", 1, 2},
		{"above max", 5000, 3600},
		{"valid", 600, 600},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := tmp + "/" + tt.name + ".yaml"
			data := `
poll_interval_seconds: ` + itoa(tt.input) + `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
			if err := os.WriteFile(path, []byte(data), 0644); err != nil {
				t.Fatal(err)
			}
			cfg, err := ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.PollIntervalSeconds != tt.expected {
				t.Errorf("expected %d, got %d", tt.expected, cfg.PollIntervalSeconds)
			}
		})
	}
}

func TestParseFile_MaxAgeValidation(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    max_age: "not-a-duration"
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for invalid max_age, got nil")
	}
}

func TestParseFile_ValidMaxAge(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    max_age: "24h"
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := ParseFile(path)
	if err != nil {
		t.Fatalf("expected no error for valid max_age: %v", err)
	}
	if cfg.Rules[0].MaxAge != "24h" {
		t.Errorf("expected max_age '24h', got %q", cfg.Rules[0].MaxAge)
	}
}

func TestParseFile_MissingNotifierConfig(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["telegram"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for missing telegram config, got nil")
	}
}

func TestParseFile_AtLeastOneRule(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules: []
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for empty rules, got nil")
	}
}

func TestParseFile_UnknownNotifier(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	data := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["discord"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for unknown notifier, got nil")
	}
}

func TestParseFile_FileNotFound(t *testing.T) {
	_, err := ParseFile("/nonexistent/config.yaml")
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

func TestParseFile_InvalidYAML(t *testing.T) {
	tmp := t.TempDir()
	path := tmp + "/config.yaml"

	if err := os.WriteFile(path, []byte("{{{invalid yaml"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseFile(path)
	if err == nil {
		t.Fatal("expected error for invalid YAML, got nil")
	}
}

func TestManager_ReloadKeepOldOnError(t *testing.T) {
	tmp := t.TempDir()
	validPath := tmp + "/valid.yaml"
	invalidPath := tmp + "/invalid.yaml"

	validData := `
upwork:
  client_id: "test-id"
  client_secret: "test-secret"
rules:
  - name: "go-jobs"
    keywords: ["go"]
    notifiers: ["email"]
notifiers:
  email:
    smtp_host: "smtp.example.com"
    smtp_port: 587
    username: "user"
    password: "pass"
    from: "from@example.com"
    to: "to@example.com"
`
	if err := os.WriteFile(validPath, []byte(validData), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invalidPath, []byte("{{{bad yaml"), 0644); err != nil {
		t.Fatal(err)
	}

	m := NewManager(nil)
	if err := m.Load(validPath); err != nil {
		t.Fatal(err)
	}

	first := m.Get()
	if first == nil {
		t.Fatal("expected config after load")
	}

	if err := m.Reload(invalidPath); err == nil {
		t.Fatal("expected error on reload of invalid config")
	}

	second := m.Get()
	if second != first {
		t.Fatal("config pointer should be unchanged after failed reload")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	if neg {
		s = "-" + s
	}
	return s
}
