package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// GlobalFile is the name of the top-level configuration file.
const GlobalFile = "klyft.toml"

// Reserved directory names determine the file kind.
const (
	DirRequests = "requests"
	DirForms    = "forms"
	DirKlyfts   = "klyfts"
	DirViews    = "views"
)

// unitDirs lists the recognised top-level directories.
var unitDirs = []string{DirRequests, DirForms, DirKlyfts, DirViews}

// LoadAndValidate reads a configuration directory and checks what it read.
//
// The two steps are always taken together, and in this order: validation only
// runs on what parsed. A file that failed to load is not in the returned Config,
// so checking references into it would produce a second, confusing error about
// something the reader already knows is broken.
//
// Callers differ only in how they report the diagnostics, so they share this and
// keep their own reporting.
func LoadAndValidate(root string) (*Config, Diagnostics, error) {
	cfg, diags, err := Load(root)
	if err != nil {
		return nil, diags, err
	}
	return cfg, append(diags, validateLoaded(cfg, diags)...), nil
}

// Load reads a configuration directory.
//
// It returns whatever it could parse along with every problem it found, rather
// than stopping at the first. A config with five mistakes should take one round
// trip to fix, not five.
//
// Prefer [LoadAndValidate] unless you genuinely want the parse without the
// checks.
//
// The returned error covers only problems reading the directory at all. Problems
// with the configuration itself arrive as Diagnostics, and the caller decides
// what to do about warnings.
func Load(root string) (*Config, Diagnostics, error) {
	// os.Root rather than os.DirFS: it refuses to follow a symlink out of the
	// config directory, so a config cannot reach the rest of the filesystem.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, fmt.Errorf("opening config directory: %w", err)
	}
	//nolint:errcheck // read-only directory handle, close failure is not actionable
	defer dir.Close()

	cfg, diags := LoadFS(dir.FS())
	cfg.Root = root
	return cfg, diags, nil
}

// LoadFS decodes a project from a filesystem rooted at klyft.toml. A project
// loaded from an embedded filesystem has no directory to reopen on reload.
func LoadFS(fsys fs.FS) (*Config, Diagnostics) {
	var diags Diagnostics
	cfg := &Config{
		Request: make(map[string]*Request),
		Form:    make(map[string]*Form),
		Klyft:   make(map[string]*Klyft),
		View:    make(map[string]*View),
	}

	loadGlobal(fsys, cfg, &diags)
	loadNamespace(fsys, ".", cfg, &diags)
	return cfg, diags
}

// loadGlobal reads klyft.toml.
func loadGlobal(fsys fs.FS, cfg *Config, diags *Diagnostics) {
	cfg.CheckedFiles = append(cfg.CheckedFiles, GlobalFile)
	cfg.globalFailed = true
	data, err := fs.ReadFile(fsys, GlobalFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     GlobalFile,
				Summary:  GlobalFile + " is missing",
				Detail:   "Every klyft config needs one, even if it only sets a title.",
			})
			return
		}
		diags.Errorf(GlobalFile, 0, "cannot read: %v", err)
		return
	}

	global := Global{File: GlobalFile}
	md, err := toml.Decode(string(data), &global)
	if err != nil {
		addTOMLError(diags, GlobalFile, err)
		return
	}
	cfg.globalFailed = false
	cfg.Global = global
	cfg.Global.PortWritten = md.IsDefined("server", "port")
	checkKeys(diags, GlobalFile, md, &cfg.Global, globalKeys())
	for i := range cfg.Global.Sidebar {
		item := &cfg.Global.Sidebar[i]
		item.View = strings.TrimPrefix(item.View, "./")
		item.Klyft = strings.TrimPrefix(item.Klyft, "./")
	}
}

// Namespaces contain other namespaces and the four reserved type directories.
func loadNamespace(fsys fs.FS, dir string, cfg *Config, d *Diagnostics) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		d.Errorf(dir, 0, "cannot read: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		file := path.Join(dir, name)
		switch {
		case entry.IsDir() && slices.Contains(unitDirs, name):
			loadUnits(fsys, dir, name, cfg, d)
		case entry.IsDir():
			loadNamespace(fsys, file, cfg, d)
		case file != GlobalFile && strings.HasSuffix(name, ".toml"):
			d.Add(Diagnostic{Severity: SeverityError, File: file, Summary: fmt.Sprintf("%q sits outside a recognised config directory", file), Detail: "Use one of: " + strings.Join(unitDirs, ", "), Hint: hintNearest(path.Base(dir), unitDirs)})
		}
	}
}

func loadUnits(fsys fs.FS, ns, kind string, cfg *Config, d *Diagnostics) {
	dir := path.Join(ns, kind)
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		d.Errorf(dir, 0, "cannot read: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		file := path.Join(dir, name)
		if entry.IsDir() {
			d.Errorf(file, 0, "put the namespace before %s, which holds files directly", kind)
			continue
		}
		if !strings.HasSuffix(name, ".toml") {
			d.Warnf(file, 0, "ignored: klyft only reads .toml files")
			continue
		}
		cfg.CheckedFiles = append(cfg.CheckedFiles, file)
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			d.Errorf(file, 0, "cannot read: %v", err)
			continue
		}
		decodeUnit(kind, path.Join(ns, strings.TrimSuffix(name, ".toml")), file, string(data), cfg, d)
	}
}

// decodeUnit parses one file into its kind and records document block order.
func decodeUnit(unit, id, file, src string, cfg *Config, diags *Diagnostics) {
	n := normalizer{file: file, id: id, d: diags, cfg: cfg}
	switch unit {
	case DirRequests:
		v, md, err := DecodeRequest(id, file, src)
		if err != nil {
			addTOMLError(diags, file, err)
			return
		}
		if !checkKeys(diags, file, md, v, requestKeys()) {
			return
		}
		n.poll(v.Poll)
		cfg.Request[id] = v

	case DirForms:
		v := &Form{ID: id, File: file}
		md, ok := n.decodeOrdered(src, v, formKeys())
		if !ok {
			return
		}
		v.InputOrder = TableKeys(md, "input")
		n.form(v, md.Keys())
		cfg.Form[id] = v

	case DirKlyfts:
		v := &Klyft{ID: id, File: file}
		md, ok := n.decodeOrdered(src, v, klyftKeys())
		if !ok {
			return
		}
		v.MetaOrder = TableKeys(md, MetaTable)
		n.klyft(v, md)
		cfg.Klyft[id] = v

	case DirViews:
		v := &View{ID: id, File: file}
		md, ok := n.decodeOrdered(src, v, viewKeys())
		if !ok {
			return
		}
		n.view(v, md)
		cfg.View[id] = v
	}
}

// Keep the parsed document until the order checks have seen the original
// table shapes. Decoding into typed slices erases that distinction.
func (n *normalizer) decodeOrdered(src string, unit any, known []string) (toml.MetaData, bool) {
	var document toml.Primitive
	md, err := toml.Decode(src, &document)
	if err != nil {
		addTOMLError(n.d, n.file, err)
		return md, false
	}
	if !checkKeys(n.d, n.file, md, unit, known) || !n.validBlocks(md) {
		return md, false
	}
	if (md.IsDefined(BlockStep) || md.IsDefined(BlockWidget)) && !n.validNestedBlocks(md, document) {
		return md, false
	}
	if err := md.PrimitiveDecode(document, unit); err != nil {
		addTOMLError(n.d, n.file, err)
		return md, false
	}
	return md, true
}

// addTOMLError turns a decode failure into a located diagnostic.
//
// BurntSushi reports a line and the offending text for parse errors, which is
// most of what a reader needs, so the work here is getting it out of the error
// type rather than restating it.
func addTOMLError(diags *Diagnostics, file string, err error) {
	var parseErr toml.ParseError
	if errors.As(err, &parseErr) {
		diags.Add(Diagnostic{
			Severity: SeverityError,
			File:     file,
			Line:     parseErr.Position.Line,
			Summary:  parseErr.Message,
		})
		return
	}

	diags.Errorf(file, 0, "%v", err)
}

// checkKeys rejects unknown schema names before normalization can use a
// different block order from the one the decoder saw.
func checkKeys(diags *Diagnostics, file string, md toml.MetaData, unit any, known []string) bool {
	fields := make(schemaFields)
	var keys []string
	for _, k := range md.Keys() {
		if unknown := fields.unknownKey(unit, k); unknown != nil {
			keys = append(keys, unknown.String())
		}
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)

	for _, k := range keys {
		d := Diagnostic{
			Severity: SeverityError,
			File:     file,
			Summary:  fmt.Sprintf("unknown key %q", k),
		}
		// Suggest against the last path segment, since that is the part a
		// reader mistyped.
		if leaf := k[strings.LastIndex(k, ".")+1:]; leaf != "" && len(known) > 0 {
			d.Hint = hintNearest(leaf, known)
		}
		diags.Add(d)
	}
	return len(keys) == 0
}

// hintNearest suggests the closest recognised name, so a typo gets a fix rather
// than just a rejection.
func hintNearest(got string, options []string) string {
	if best := NearestName(got, options); best != "" {
		return fmt.Sprintf("Did you mean %q?", best)
	}
	return ""
}

// NearestName returns a close spelling correction when the best match is unique.
func NearestName(got string, options []string) string {
	best, bestDist := "", -1
	for _, opt := range options {
		d := editDistance(got, opt)
		if bestDist < 0 || d < bestDist {
			best, bestDist = opt, d
		} else if d == bestDist && opt != best {
			best = ""
		}
	}
	// Beyond a small edit distance the suggestion is noise rather than help.
	//
	// And nothing at all at zero: the options are every key the type tree holds
	// at any depth, so a name that is valid deeper down matches itself exactly.
	// An unknown `label` on a view answering "Did you mean label?" tells the
	// reader the key is both wrong and right.
	if bestDist <= 0 || bestDist > 3 {
		return ""
	}
	return best
}

// editDistance is Levenshtein distance, used to suggest the nearest recognised
// name for a mistyped directory or key.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}
