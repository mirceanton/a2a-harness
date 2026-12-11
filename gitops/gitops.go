// Package gitops embeds the agent and team bundle templates so the render
// package works both as a CLI and as a library imported by the backend (T28).
package gitops

import "embed"

// Templates holds the text/template sources for the agent and team bundles.
//
//go:embed templates
var Templates embed.FS
