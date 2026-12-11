//go:build !dev

package main

import (
	"errors"

	"harness/internal/everytime"
	"harness/internal/llm"
	"harness/internal/llm/providers"
	"harness/internal/study/web"
)

// checkBuild refuses to start a production build that could not sign anyone in.
func checkBuild(_ string, google web.Google) error {
	if google.ClientID == "" || google.ClientSecret == "" {
		return errors.New("missing GOOGLE_CLIENT_ID or GOOGLE_CLIENT_SECRET")
	}
	return nil
}

// everytimeClient asks Everytime itself.
func everytimeClient() *everytime.Client { return everytime.New() }

// providerSet is the real providers and nothing else.
func providerSet() ([]providers.Info, func(name, apiKey string) (llm.Provider, error)) {
	return providers.List(), func(name, apiKey string) (llm.Provider, error) {
		return providers.New(name, apiKey, nil)
	}
}
