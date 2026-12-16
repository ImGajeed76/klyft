// Package examples embeds the shipped Skiff project for demo and export.
package examples

import "embed"

// Skiff contains just the example TOML files, under skiff/.
//
//go:embed skiff/*.toml skiff/*/*.toml
var Skiff embed.FS
