package ai

import (
	"strings"
	"testing"
)

func validProfile() Profile {
	return Profile{
		ID:            "profile-1",
		Name:          "local",
		Kind:          ProviderOpenAI,
		BaseURL:       "http://127.0.0.1:11434/v1",
		Model:         "qwen2.5",
		TimeoutSec:    30,
		MaxTokens:     4096,
		ContextWindow: 32768,
		OutputReserve: 4096,
	}
}

func TestProfileValidate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mutate func(*Profile)
		bad    bool
	}{
		{name: "local openai"},
		{name: "remote anthropic", mutate: func(p *Profile) {
			p.Kind = ProviderAnthropic
			p.BaseURL = "https://api.anthropic.com"
			p.Model = "claude-sonnet"
			p.Cloud = true
		}},
		{name: "openai responses", mutate: func(p *Profile) {
			p.Kind = ProviderOpenAIResponses
			p.BaseURL = "https://maas-api.cn-huabei-1.xf-yun.com/v1"
			p.Model = "spark-x2.6"
			p.Cloud = true
		}},
		{name: "localhost alias", mutate: func(p *Profile) { p.BaseURL = "http://localhost:8080/v1" }},
		{name: "empty id", mutate: func(p *Profile) { p.ID = " " }, bad: true},
		{name: "empty name", mutate: func(p *Profile) { p.Name = "" }, bad: true},
		{name: "unknown kind", mutate: func(p *Profile) { p.Kind = "other" }, bad: true},
		{name: "bad scheme", mutate: func(p *Profile) { p.BaseURL = "ftp://127.0.0.1/v1" }, bad: true},
		{name: "no host", mutate: func(p *Profile) { p.BaseURL = "http:///v1" }, bad: true},
		{name: "userinfo", mutate: func(p *Profile) { p.BaseURL = "http://u:p@127.0.0.1/v1" }, bad: true},
		{name: "fragment", mutate: func(p *Profile) { p.BaseURL = "http://127.0.0.1/v1#x" }, bad: true},
		{name: "remote without cloud", mutate: func(p *Profile) { p.BaseURL = "https://api.openai.com/v1" }, bad: true},
		{name: "remote http cloud", mutate: func(p *Profile) {
			p.BaseURL = "http://api.openai.com/v1"
			p.Cloud = true
		}, bad: true},
		{name: "long key", mutate: func(p *Profile) { p.APIKey = strings.Repeat("k", maxKeyBytes+1) }, bad: true},
		{name: "control in model", mutate: func(p *Profile) { p.Model = "a\nb" }, bad: true},
		{name: "zero timeout", mutate: func(p *Profile) { p.TimeoutSec = 0 }, bad: true},
		{name: "huge timeout", mutate: func(p *Profile) { p.TimeoutSec = maxTimeoutSec + 1 }, bad: true},
		{name: "zero max tokens", mutate: func(p *Profile) { p.MaxTokens = 0 }, bad: true},
		{name: "small context", mutate: func(p *Profile) { p.ContextWindow = minContextWindow - 1 }, bad: true},
		{name: "reserve equals context", mutate: func(p *Profile) { p.OutputReserve = p.ContextWindow }, bad: true},
		{name: "negative reserve", mutate: func(p *Profile) { p.OutputReserve = -1 }, bad: true},
		{name: "too many headers", mutate: func(p *Profile) {
			p.Headers = make(map[string]string, maxHeaders+1)
			for i := 0; i <= maxHeaders; i++ {
				p.Headers[string(rune('a'+i))] = "v"
			}
		}, bad: true},
		{name: "reserved header", mutate: func(p *Profile) { p.Headers = map[string]string{"Authorization": "x"} }, bad: true},
		{name: "control in header", mutate: func(p *Profile) { p.Headers = map[string]string{"X-Test": "a\nb"} }, bad: true},
		{name: "valid headers", mutate: func(p *Profile) { p.Headers = map[string]string{"X-Test": "v"} }},
		{name: "bad proxy scheme", mutate: func(p *Profile) { p.Proxy = "ftp://proxy:3128" }, bad: true},
		{name: "bad proxy url", mutate: func(p *Profile) { p.Proxy = "not a url" }, bad: true},
		{name: "valid proxy", mutate: func(p *Profile) { p.Proxy = "http://proxy:3128" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			profile := validProfile()
			if tc.mutate != nil {
				tc.mutate(&profile)
			}
			err := profile.Validate()
			if tc.bad && err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
			if !tc.bad && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestProfileRedacted(t *testing.T) {
	t.Parallel()

	profile := validProfile()
	profile.APIKey = "sk-super-secret-1234"
	profile.Headers = map[string]string{"X-Test": "v"}

	redacted := profile.Redacted()
	if strings.Contains(redacted.APIKey, "super-secret") {
		t.Fatalf("Redacted() leaked key: %q", redacted.APIKey)
	}
	if !strings.HasSuffix(redacted.APIKey, "1234") {
		t.Fatalf("Redacted() = %q, want masked suffix", redacted.APIKey)
	}
	if profile.APIKey != "sk-super-secret-1234" {
		t.Fatal("Redacted() mutated original")
	}
	redacted.Headers["X-Test"] = "changed"
	if profile.Headers["X-Test"] != "v" {
		t.Fatal("Redacted() shared header map with original")
	}

	profile.APIKey = "abc"
	if got := profile.Redacted().APIKey; got != "[redacted]" {
		t.Fatalf("Redacted(short) = %q", got)
	}
}

func TestDefaultPrefsAndValidate(t *testing.T) {
	t.Parallel()

	prefs := DefaultPrefs()
	if err := prefs.Validate(); err != nil {
		t.Fatalf("default prefs invalid: %v", err)
	}
	if prefs.AllowCommandExecution {
		t.Fatal("command execution must default to off")
	}
	if !prefs.PreviewBeforeSend || prefs.ContextLines != 50 {
		t.Fatalf("unexpected defaults: %+v", prefs)
	}

	cases := []struct {
		name   string
		mutate func(*Prefs)
	}{
		{name: "bad rule", mutate: func(p *Prefs) { p.RedactionRules = []string{" "} }},
		{name: "too many rules", mutate: func(p *Prefs) {
			p.RedactionRules = make([]string, maxRules+1)
			for i := range p.RedactionRules {
				p.RedactionRules[i] = "rule"
			}
		}},
		{name: "negative context lines", mutate: func(p *Prefs) { p.ContextLines = -1 }},
		{name: "too many context lines", mutate: func(p *Prefs) { p.ContextLines = 201 }},
		{name: "bad approval mode", mutate: func(p *Prefs) { p.ApprovalMode = "sometimes" }},
		{name: "control in profile id", mutate: func(p *Prefs) { p.DefaultProfileID = "a\nb" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			next := DefaultPrefs()
			tc.mutate(&next)
			if err := next.Validate(); err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}
}
