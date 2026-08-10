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

// Directory names for the four file kinds. These are fixed; everything below
// them is free-form and flattened, so a config can be organised however its
// author likes without any reference breaking when a file moves.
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
	return cfg, append(diags, Validate(cfg)...), nil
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
	var diags Diagnostics

	// os.Root rather than os.DirFS: it refuses to follow a symlink out of the
	// config directory, so a config cannot reach the rest of the filesystem.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, nil, fmt.Errorf("opening config directory: %w", err)
	}
	//nolint:errcheck // read-only directory handle, close failure is not actionable
	defer dir.Close()

	fsys := dir.FS()

	cfg := &Config{
		Root:    root,
		Request: make(map[string]*Request),
		Form:    make(map[string]*Form),
		Klyft:   make(map[string]*Klyft),
		View:    make(map[string]*View),
	}

	checkTopLevel(fsys, &diags)
	loadGlobal(fsys, cfg, &diags)

	for _, unit := range unitDirs {
		loadUnitDir(fsys, unit, cfg, &diags)
	}

	return cfg, diags, nil
}

// checkTopLevel rejects unrecognised entries at the config root.
//
// A typo like `request/` instead of `requests/` would otherwise load nothing at
// all while reporting the config as valid, and finding that out costs an hour.
func checkTopLevel(fsys fs.FS, diags *Diagnostics) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		diags.Errorf("", 0, "cannot read the config directory: %v", err)
		return
	}

	known := make(map[string]bool, len(unitDirs))
	for _, d := range unitDirs {
		known[d] = true
	}

	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}

		if e.IsDir() {
			if !known[name] {
				diags.Add(Diagnostic{
					Severity: SeverityError,
					File:     name + "/",
					Summary:  fmt.Sprintf("%q is not a recognised config directory", name),
					Detail:   "klyft only looks in: " + strings.Join(unitDirs, ", "),
					Hint:     hintNearest(name, unitDirs),
				})
			}
			continue
		}

		if name != GlobalFile && strings.HasSuffix(name, ".toml") {
			diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     name,
				Summary:  fmt.Sprintf("%q sits at the config root, where only %s belongs", name, GlobalFile),
				Detail:   "Every other file goes in one of: " + strings.Join(unitDirs, ", "),
			})
		}
	}
}

// loadGlobal reads klyft.toml.
func loadGlobal(fsys fs.FS, cfg *Config, diags *Diagnostics) {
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

	cfg.Global.File = GlobalFile
	md, err := toml.Decode(string(data), &cfg.Global)
	if err != nil {
		addTOMLError(diags, GlobalFile, err)
		return
	}
	cfg.Global.PortWritten = md.IsDefined("server", "port")
	reportUnknownKeys(diags, GlobalFile, md, globalKeys())
}

// loadUnitDir walks one of the four unit directories.
//
// Nesting below the directory is free-form and flattened: a file's id is its
// basename, not its path, so moving requests/clone.toml to requests/vm/clone.toml
// never breaks a reference to "clone". The cost is that basenames must be unique
// within a kind, which is checked here.
func loadUnitDir(fsys fs.FS, unit string, cfg *Config, diags *Diagnostics) {
	if _, err := fs.Stat(fsys, unit); err != nil {
		// A config need not use every kind. A missing directory is not a
		// problem; an unreadable one is.
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		diags.Errorf(unit+"/", 0, "cannot read: %v", err)
		return
	}

	// seen maps an id to the file that already claimed it, so a duplicate can
	// name both files rather than just complaining about the second.
	seen := make(map[string]string)

	var files []string
	err := fs.WalkDir(fsys, unit, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			diags.Errorf(p, 0, "cannot read: %v", err)
			return nil
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".toml") {
			diags.Warnf(p, 0, "ignored: klyft only reads .toml files")
			return nil
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		diags.Errorf(unit+"/", 0, "cannot walk: %v", err)
		return
	}

	// Sorted by full path, which WalkDir does not give: it sorts per directory,
	// so requests/a.toml and requests/a/b.toml arrive in the opposite order.
	// Without this, which file a duplicate id blames depends on the nesting.
	slices.Sort(files)

	for _, p := range files {
		id := strings.TrimSuffix(path.Base(p), ".toml")

		if prior, dup := seen[id]; dup {
			diags.Add(Diagnostic{
				Severity: SeverityError,
				File:     p,
				Summary:  fmt.Sprintf("duplicate id %q", id),
				Detail: fmt.Sprintf(
					"Already defined by %s.\nA unit's id is its file's basename, not its path, so two files\nnamed %s.toml collide even in different subdirectories.",
					prior, id),
				Hint: "Rename one of them.",
			})
			continue
		}
		seen[id] = p

		data, readErr := fs.ReadFile(fsys, p)
		if readErr != nil {
			diags.Errorf(p, 0, "cannot read: %v", readErr)
			continue
		}
		decodeUnit(unit, id, p, string(data), cfg, diags)
	}
}

// decodeUnit parses one file into its kind and records document block order.
func decodeUnit(unit, id, file, src string, cfg *Config, diags *Diagnostics) {
	switch unit {
	case DirRequests:
		v, md, err := DecodeRequest(id, file, src)
		if err != nil {
			addTOMLError(diags, file, err)
			return
		}
		reportUnknownKeys(diags, file, md, requestKeys())
		cfg.Request[id] = v

	case DirForms:
		v := &Form{ID: id, File: file}
		md, err := toml.Decode(src, v)
		if err != nil {
			addTOMLError(diags, file, err)
			return
		}
		reportUnknownKeys(diags, file, md, formKeys())
		v.Blocks = BlockOrder(md, BlockElement, BlockRequest)
		cfg.Form[id] = v

	case DirKlyfts:
		v := &Klyft{ID: id, File: file}
		md, err := toml.Decode(src, v)
		if err != nil {
			addTOMLError(diags, file, err)
			return
		}
		reportUnknownKeys(diags, file, md, klyftKeys())
		v.MetaOrder = TableKeys(md, MetaTable)
		v.Blocks = BlockOrder(md, BlockStep, BlockRequest)
		cfg.Klyft[id] = v

	case DirViews:
		v := &View{ID: id, File: file}
		md, err := toml.Decode(src, v)
		if err != nil {
			addTOMLError(diags, file, err)
			return
		}
		reportUnknownKeys(diags, file, md, viewKeys())
		v.Blocks = BlockOrder(md, BlockWidget, BlockRequest)
		cfg.View[id] = v
	}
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

// reportUnknownKeys turns keys the decoder did not recognise into errors.
//
// Silently ignoring an unrecognised key is the worst failure mode a config
// language has. A key mistyped by one letter would read as valid, its field
// would quietly keep the zero value, and the only symptom would be behaviour
// nobody can explain. The decoder already tracks what it could not place, so the
// work here is refusing to throw that away.
func reportUnknownKeys(diags *Diagnostics, file string, md toml.MetaData, known []string) {
	undecoded := md.Undecoded()
	if len(undecoded) == 0 {
		return
	}

	keys := make([]string, 0, len(undecoded))
	for _, k := range undecoded {
		keys = append(keys, k.String())
	}
	slices.Sort(keys)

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
}

// hintNearest suggests the closest recognised name, so a typo gets a fix rather
// than just a rejection.
func hintNearest(got string, options []string) string {
	best, bestDist := "", -1
	for _, opt := range options {
		d := editDistance(got, opt)
		if bestDist < 0 || d < bestDist {
			best, bestDist = opt, d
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
	return fmt.Sprintf("Did you mean %q?", best)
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
