// Package config loads, validates, and models klyft's TOML configuration.
//
// klyft's behaviour is entirely described by config, so this package is closer
// to a compiler front end than to a settings loader. It parses a directory of
// TOML files into the four file kinds (request, form, klyft, view) and reports
// precise errors before anything runs.
//
// Two properties of the config language shape everything here. Blocks execute
// strictly top to bottom and only affect what comes after them, so document
// order is semantic. And every unit declares its inputs and outputs, which is
// what makes the set of names in scope at any block knowable without running
// anything.
package config
