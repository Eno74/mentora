// Package providers is the list of model providers a user or the operator may
// pick by name. It is the only place that builds a real provider.
package providers

import (
	"fmt"
	"net/http"

	"harness/internal/llm"
	"harness/internal/llm/anthropic"
	"harness/internal/llm/openai"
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
	// images names the models whose documentation says they take image input.
	// A model that is not named gets text only.
	images map[string]bool
}

// unknownWindow is assumed for a model ID that is not in a provider's table. It
// is small on purpose: planning for too little splits the input into more
// parts, planning for too much makes the provider reject the request.
const unknownWindow = 128_000

// Windows as documented on 2026-11-25: DeepSeek "Models & Pricing" (1M for both
// models), Deploy "Models & Pricing" (1M for both, text and image input),
// Anthropic "Models overview" (1M), OpenRouter's model list for the OpenAI and
// OpenRouter defaults. Image input from the same pages; DeepSeek's API takes
// text only.
var list = []Info{
	{Name: "deepseek", Label: "DeepSeek", DefaultModel: "deepseek-flash", windows: map[string]int{
		"deepseek-flash":  1_000_000,
		"deepseek-v4-pro": 1_000_000,
	}},
	{Name: "deploy", Label: "Deploy", DefaultModel: "deepseek-ai/deepseek-v4.1-flash-1017", windows: map[string]int{
		"deepseek-ai/deepseek-v4.1-flash-1017": 1_000_000,
		"zai-org/glm-5.3-flash":                1_000_000,
	}, images: map[string]bool{
		"deepseek-ai/deepseek-v4.1-flash-1017": true,
		"zai-org/glm-5.3-flash":                true,
	}},
	{Name: anthropic.Name, Label: "Anthropic", DefaultModel: "claude-sonnet-5-5", windows: map[string]int{
		"claude-fable-5-2":  1_000_000,
		"claude-opus-5-5":   1_000_000,
		"claude-sonnet-5-5": 1_000_000,
		"claude-haiku-5-5":  1_000_000,
	}, images: map[string]bool{
		"claude-fable-5-2":  true,
		"claude-opus-5-5":   true,
		"claude-sonnet-5-5": true,
		"claude-haiku-5-5":  true,
	}},
	{Name: "openai", Label: "OpenAI", DefaultModel: "gpt-6.2-astra", windows: map[string]int{
		"gpt-6.2-astra": 1_050_000,
	}, images: map[string]bool{"gpt-6.2-astra": true}},
	{Name: "openrouter", Label: "OpenRouter", DefaultModel: "anthropic/claude-sonnet-5.5", windows: map[string]int{
		"anthropic/claude-sonnet-5.5": 1_000_000,
		"openai/gpt-6.2-astra":        1_050_000,
	}, images: map[string]bool{
		"anthropic/claude-sonnet-5.5": true,
		"openai/gpt-6.2-astra":        true,
	}},
}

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
	if _, ok := Lookup(name); !ok {
		return nil, fmt.Errorf("providers: %q is not an allowed provider", name)
	}
	if name == anthropic.Name {
		return anthropic.New(apiKey, client), nil
	}
	return openai.New(name, apiKey, client)
}
