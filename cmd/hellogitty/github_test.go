//go:build !e2e

package main

import (
	"strings"
	"testing"

	"github.com/FawwazLawal/hellogitty/internal/config"
)

func TestGitHubClientNeedsAToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	if gh, err := githubClient(&config.Config{}); err == nil || gh != nil || !strings.Contains(err.Error(), "GITHUB_TOKEN is not set") {
		t.Fatalf("without a token: client %v, err %v", gh != nil, err)
	}
	t.Setenv("GITHUB_TOKEN", "some-token")
	gh, err := githubClient(&config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if gh.BaseURL != "https://api.github.com" {
		t.Fatalf("the shipped build asks %s", gh.BaseURL)
	}
}
