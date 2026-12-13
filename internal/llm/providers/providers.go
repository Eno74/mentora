// Package providers is the list of model providers a user or the operator may
// pick by name. It is the only place that builds a real provider.
package providers

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"harness/internal/llm"
	"harness/internal/llm/anthropic"
	"harness/internal/llm/openai"
	"harness/internal/publicnet"
)

// Info describes one provider for a settings screen and for planning.
type Info struct {
	Name         string
	Label        string
	DefaultModel string
	// Local marks an AI CLI on the user's own computer (the desktop app only):
	// it has no API key and no llm.Provider, a run is handed to it whole.
	Local bool
	// window is the context window assumed for a model not in windows, when
	// it is not 0.
	window int
	// allImages means every model takes image input.
	allImages bool
	// windows holds the context window, in tokens, of the models whose size was
	// read from the provider's documentation.
	windows map[string]int
	// outputs holds the most output tokens, reasoning included, that one call
	// of these models may ask for, from the provider's documentation.
	outputs map[string]int
	// images names the models whose documentation says they take image input.
	// A model that is not named gets text only.
	images map[string]bool
	// light is the provider's small, cheap model that every key of it may
	// use, for short side tasks; "" when none is known.
	light string
}

// unknownWindow is assumed for a model ID that is not in a provider's table. It
// is small on purpose: planning for too little splits the input into more
// parts, planning for too much makes the provider reject the request.
const unknownWindow = 128_000

// unknownOutput is the output limit asked for with a model that is not in a
// provider's outputs. Every model of the supported providers takes it.
const unknownOutput = 32_000

// Windows as documented on 2026-11-25: DeepSeek "Models & Pricing" (1M for both
// models), Deploy "Models & Pricing" (1M for both, text and image input),
// Anthropic "Models overview" (1M), OpenRouter's model list for the OpenAI and
// OpenRouter defaults. Image input from the same pages; DeepSeek's API takes
// text only.
//
// Output limits as documented on 2026-12-12: DeepSeek "Models & Pricing"
// (maximum 384K for both models), Anthropic's model pages (128K on the
// Messages API for all four), OpenAI's model page of gpt-6.2-astra (128,000),
// OpenRouter's model list (max_completion_tokens 128,000 for both defaults).
// Deploy gives no limit on its model pages; its own setup guide for agent
// harnesses sets 32,768 for DeepSeek-V4.1-Flash-1017, and GLM-5.3-Flash is
// left at unknownOutput.
var list = []Info{
	{Name: "deepseek", Label: "DeepSeek", DefaultModel: "deepseek-flash", light: "deepseek-flash", windows: map[string]int{
		"deepseek-flash":  1_000_000,
		"deepseek-v4-pro": 1_000_000,
	}, outputs: map[string]int{
		"deepseek-flash":  384_000,
		"deepseek-v4-pro": 384_000,
	}},
	{Name: "deploy", Label: "Deploy", DefaultModel: "deepseek-ai/deepseek-v4.1-flash-1017", windows: map[string]int{
		"deepseek-ai/deepseek-v4.1-flash-1017": 1_000_000,
		"zai-org/glm-5.3-flash":                1_000_000,
	}, outputs: map[string]int{
		"deepseek-ai/deepseek-v4.1-flash-1017": 32_768,
	}, images: map[string]bool{
		"deepseek-ai/deepseek-v4.1-flash-1017": true,
		"zai-org/glm-5.3-flash":                true,
	}},
	{Name: anthropic.Name, Label: "Anthropic", DefaultModel: "claude-sonnet-5-5", light: "claude-haiku-5-5", windows: map[string]int{
		"claude-fable-5-2":  1_000_000,
		"claude-opus-5-5":   1_000_000,
		"claude-sonnet-5-5": 1_000_000,
		"claude-haiku-5-5":  1_000_000,
	}, outputs: map[string]int{
		"claude-fable-5-2":  128_000,
		"claude-opus-5-5":   128_000,
		"claude-sonnet-5-5": 128_000,
		"claude-haiku-5-5":  128_000,
	}, images: map[string]bool{
		"claude-fable-5-2":  true,
		"claude-opus-5-5":   true,
		"claude-sonnet-5-5": true,
		"claude-haiku-5-5":  true,
	}},
	{Name: "openai", Label: "OpenAI", DefaultModel: "gpt-6.2-astra", windows: map[string]int{
		"gpt-6.2-astra": 1_050_000,
	}, outputs: map[string]int{"gpt-6.2-astra": 128_000}, images: map[string]bool{"gpt-6.2-astra": true}},
	{Name: "openrouter", Label: "OpenRouter", DefaultModel: "anthropic/claude-sonnet-5.5", windows: map[string]int{
		"anthropic/claude-sonnet-5.5": 1_000_000,
		"openai/gpt-6.2-astra":        1_050_000,
	}, outputs: map[string]int{
		"anthropic/claude-sonnet-5.5": 128_000,
		"openai/gpt-6.2-astra":        128_000,
	}, images: map[string]bool{
		"anthropic/claude-sonnet-5.5": true,
		"openai/gpt-6.2-astra":        true,
	}},
	// Gemini API "Models" (2026-12-12): the Gemini 4 text models take 1M
	// tokens and read pictures; Neon is the middle one.
	{Name: "google", Label: "Google", DefaultModel: "gemini-4-neon", windows: map[string]int{
		"gemini-4-carbon":   1_000_000,
		"gemini-4-neon":     1_000_000,
		"gemini-4-hydrogen": 1_000_000,
	}, images: map[string]bool{
		"gemini-4-carbon":   true,
		"gemini-4-neon":     true,
		"gemini-4-hydrogen": true,
	}},
	// Any OpenAI-compatible service, at the address the user gives (NewCustom).
	// Nothing is known of its models: no default, the small window.
	{Name: Custom, Label: "OpenAI 호환"},
}

// Custom is the provider at an address the user typed: built with NewCustom,
// never with New.
const Custom = openai.Custom

// List returns the providers in display order.
func List() []Info { return append([]Info(nil), list...) }

// LocalDefaultModel is the model of a local CLI that leaves the choice to the
// CLI's own settings.
const LocalDefaultModel = "default"

// LocalInfo describes an AI CLI on the user's computer for planning and for
// the settings screen. window is assumed for every model; every model is
// taken to read pictures, which all supported CLIs do. New does not build it.
func LocalInfo(name, label string, window int) Info {
	return Info{Name: name, Label: label, DefaultModel: LocalDefaultModel, Local: true, window: window, allImages: true}
}

// Lookup returns the provider called name.
func Lookup(name string) (Info, bool) {
	for _, p := range list {
		if p.Name == name {
			return p, true
		}
	}
	return Info{}, false
}

// ContextWindow is the number of tokens to plan for when model runs on this
// provider.
func (i Info) ContextWindow(model string) int {
	if n, ok := i.windows[model]; ok {
		return n
	}
	if i.window > 0 {
		return i.window
	}
	return unknownWindow
}

// MaxOutput is the output limit, reasoning included, to ask for in one call
// of model on this provider. A local CLI sets its own; it is not asked for.
func (i Info) MaxOutput(model string) int {
	if n, ok := i.outputs[model]; ok {
		return n
	}
	return unknownOutput
}

// LightModel is the model for a short side task of a key set to model: the
// provider's small model when one is known, else model itself.
func (i Info) LightModel(model string) string {
	if i.light != "" {
		return i.light
	}
	return model
}

// Images reports whether model takes image input on this provider.
func (i Info) Images(model string) bool { return i.allImages || i.images[model] }

// WithImages returns i with models taking image input, for a provider that is
// not in this package's list (the dev build's fake).
func (i Info) WithImages(models ...string) Info {
	images := map[string]bool{}
	for m, ok := range i.images {
		images[m] = ok
	}
	for _, m := range models {
		images[m] = true
	}
	i.images = images
	return i
}

// New builds the provider called name for one API key. client nil means the
// hardened default; tests pass one that points at a local server.
func New(name, apiKey string, client *http.Client) (llm.Provider, error) {
	if _, ok := Lookup(name); !ok || name == Custom {
		return nil, fmt.Errorf("providers: %q is not an allowed provider", name)
	}
	if name == anthropic.Name {
		return anthropic.New(apiKey, client), nil
	}
	return openai.New(name, apiKey, client)
}

// NewCustom builds the OpenAI-compatible provider at baseURL, an address
// CheckBaseURL returned. client nil means one that connects only to public
// addresses on ports 80 and 443, through no proxy and following no redirect.
func NewCustom(baseURL, apiKey string, client *http.Client) llm.Provider {
	if client == nil {
		client = publicClient()
	}
	return openai.NewCustom(baseURL, apiKey, client)
}

// ErrPrivate is a connection to a custom provider refused because its
// address is not a public one.
var ErrPrivate = errors.New("providers: not a public web address")

var publicClient = sync.OnceValue(func() *http.Client {
	client := llm.NewHTTPClient()
	transport := client.Transport.(*http.Transport)
	transport.Proxy = nil
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second, Control: publicnet.Control(ErrPrivate)}
	transport.DialContext = dialer.DialContext
	return client
})

// ErrBaseURL is an address CheckBaseURL does not accept.
var ErrBaseURL = errors.New("providers: not an https address of an OpenAI-compatible service")

// CheckBaseURL returns the address of an OpenAI-compatible service the way
// NewCustom takes it: https, a host name or address, port 443, no account,
// query or fragment, and without a trailing slash or the /chat/completions a
// user may have copied with it.
func CheckBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return "", ErrBaseURL
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	path = strings.TrimSuffix(path, "/chat/completions")
	return "https://" + host + path, nil
}
