// Package config loads, validates, and models klyft's TOML configuration.
//
// klyft's behaviour is entirely described by config, so this package is closer
// to a compiler front end than to a settings loader. It parses a directory of
// TOML files into the four file kinds (request, form, klyft, view), resolves
// references between them, and reports precise errors before anything runs.
//
// Two properties of the config language shape everything here:
//
// Blocks execute strictly top to bottom and only affect what comes after them,
// so document order is semantic. A TOML decoder loses the interleaving between
// sibling arrays of tables, which is why [BlockOrder] exists.
//
// The set of variable names in scope at any block is knowable without running
// anything, because every unit declares its inputs and outputs. That is what
// lets `klyft verify` catch a wiring mistake at load time rather than leaving it
// for the browser to discover.
package config
