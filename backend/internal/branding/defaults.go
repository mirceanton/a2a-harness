package branding

import "embed"

// DefaultIcons are the bundled fallback icons returned when the operator
// has not supplied an icon file. They are embedded at build time.
//
//go:embed defaults/*
var DefaultIcons embed.FS
