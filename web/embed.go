// Package web embeds the static administration interface.
package web

import "embed"

// FS contains the built-in single-page administration UI (no Node required).
//
//go:embed static/*
var FS embed.FS
