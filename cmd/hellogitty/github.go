//go:build !e2e

package main

import (
	"errors"
	"os"

	"github.com/FawwazLawal/hellogitty/internal/config"
	"github.com/FawwazLawal/hellogitty/internal/github"
)

const buildNote = ""

// githubClient makes the client for every request to GitHub. The browser tests' build replaces this
// file with github_e2e.go; in this one the address is not a setting.
func githubClient(*config.Config) (*github.Client, error) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		return nil, errors.New("GITHUB_TOKEN is not set. Export a read-only GitHub token and start again.")
	}
	return github.New(token), nil
}
