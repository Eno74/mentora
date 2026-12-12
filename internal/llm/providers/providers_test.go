package providers

import (
	"context"
	"errors"
	"testing"

	"harness/internal/llm"
)

func TestOnlyListedProvidersCanBeBuilt(t *testing.T) {
	for _, info := range List() {
		if info.Name == Custom {
			continue
		}
		if p, err := New(info.Name, "key", nil); err != nil || p == nil {
			t.Errorf("%s: %v", info.Name, err)
		}
	}
	// "fake" exists only where a dev build adds it; this package never builds
	// it. The custom provider needs its address: NewCustom.
	for _, name := range []string{"", "fake", "https://evil.example/v1", "DeepSeek", Custom} {
		if _, err := New(name, "key", nil); err == nil {
			t.Errorf("New(%q) built a provider", name)
		}
	}
}

func TestCustomAddressIsAnHTTPSServiceAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://llm.example.com/v1":                      "https://llm.example.com/v1",
		" https://LLM.example.com/v1/ ":                   "https://llm.example.com/v1",
		"https://llm.example.com:443/v1/chat/completions": "https://llm.example.com/v1",
		"https://llm.example.com":                         "https://llm.example.com",
	} {
		if got, err := CheckBaseURL(raw); err != nil || got != want {
			t.Errorf("CheckBaseURL(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"", "llm.example.com/v1", "http://llm.example.com/v1", "https://user:pw@llm.example.com/v1",
		"https://llm.example.com:8443/v1", "https://llm.example.com/v1?key=x", "https://llm.example.com/v1#x",
		"ftp://llm.example.com", "https:///v1",
	} {
		if got, err := CheckBaseURL(raw); err == nil {
			t.Errorf("CheckBaseURL(%q) accepted %q", raw, got)
		}
	}
}

// The address is the user's: without a client of the caller's, the custom
// provider does not connect to this machine or its network, whatever the
// name resolves to.
func TestCustomProviderReachesOnlyPublicAddresses(t *testing.T) {
	for _, base := range []string{"https://127.0.0.1/v1", "https://localhost/v1", "https://10.0.0.8/v1", "https://[::1]/v1", "https://169.254.169.254/latest"} {
		p := NewCustom(base, "sk-0123456789abcdefghijk", nil).(llm.ModelLister)
		if _, err := p.Models(context.Background()); !errors.Is(err, ErrPrivate) {
			t.Errorf("%s: %v, want ErrPrivate", base, err)
		}
	}
}

func TestUnknownModelIsPlannedWithASmallWindow(t *testing.T) {
	deepseek, _ := Lookup("deepseek")
	if got := deepseek.ContextWindow("deepseek-flash"); got != 1_000_000 {
		t.Errorf("deepseek-flash: %d", got)
	}
	if known, unknown := deepseek.ContextWindow("deepseek-flash"), deepseek.ContextWindow("some-future-model"); unknown >= known {
		t.Errorf("unknown model planned with %d tokens, known with %d", unknown, known)
	}
}

func TestDeployDefaultAndModelWindows(t *testing.T) {
	deploy, _ := Lookup("deploy")
	for _, model := range []string{deploy.DefaultModel, "zai-org/glm-5.3-flash"} {
		if deploy.ContextWindow(model) != 1_000_000 {
			t.Errorf("deploy %s: window %d", model, deploy.ContextWindow(model))
		}
	}
	if deploy.DefaultModel != "deepseek-ai/deepseek-v4.1-flash-1017" {
		t.Errorf("deploy: default %q", deploy.DefaultModel)
	}
}
