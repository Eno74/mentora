package providers

import "testing"

func TestOnlyListedProvidersCanBeBuilt(t *testing.T) {
	for _, info := range List() {
		if p, err := New(info.Name, "key", nil); err != nil || p == nil {
			t.Errorf("%s: %v", info.Name, err)
		}
	}
	// "fake" exists only where a dev build adds it; this package never builds it.
	for _, name := range []string{"", "fake", "https://evil.example/v1", "DeepSeek"} {
		if _, err := New(name, "key", nil); err == nil {
			t.Errorf("New(%q) built a provider", name)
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

// Pictures go only to the Deploy models documented to read them; a model
// whose input is not known gets none.
func TestOnlyModelsThatReadPicturesAreSentThem(t *testing.T) {
	deploy, _ := Lookup("deploy")
	for _, model := range []string{deploy.DefaultModel, "zai-org/glm-5.3-flash"} {
		if !deploy.ReadsImages(model) || deploy.ContextWindow(model) != 1_000_000 {
			t.Errorf("deploy %s: images %t, window %d", model, deploy.ReadsImages(model), deploy.ContextWindow(model))
		}
	}
	if deploy.DefaultModel != "deepseek-ai/deepseek-v4.1-flash-1017" || deploy.ReadsImages("some-future-model") {
		t.Errorf("deploy: default %q, unknown model reads pictures: %t", deploy.DefaultModel, deploy.ReadsImages("some-future-model"))
	}
}
