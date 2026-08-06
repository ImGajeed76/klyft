package eval

import "sync"

// Cache compiles each distinct expression once and reuses it.
//
// The same handful of templates are evaluated on every keystroke, every refresh
// tick and every request, so compiling per use would be pure waste. A config is
// small and bounded, so entries are never evicted: the cache converges on the
// config's expressions and stops growing.
//
// Safe for concurrent use, which matters because the server evaluates templates
// on whatever goroutine is handling a request.
type Cache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

// cacheEntry stores the outcome of compiling, including failure.
//
// A failed compile is remembered so a broken expression is not re-parsed on
// every render. Validation should have caught it long before, but a renderer
// that hammers the parser over an error is a bad way to find that out.
type cacheEntry struct {
	tmpl *Template
	err  error
}

// NewCache builds an empty cache.
func NewCache() *Cache {
	return &Cache{entries: make(map[string]cacheEntry)}
}

// Get returns the compiled template for src, compiling it on first use.
func (c *Cache) Get(src string) (*Template, error) {
	c.mu.RLock()
	entry, ok := c.entries[src]
	c.mu.RUnlock()
	if ok {
		return entry.tmpl, entry.err
	}

	tmpl, err := Compile(src)

	c.mu.Lock()
	// Another goroutine may have compiled the same source meanwhile. Compiling
	// twice is harmless and cheaper than holding the write lock across a parse,
	// so the loser simply overwrites with an identical result.
	c.entries[src] = cacheEntry{tmpl: tmpl, err: err}
	c.mu.Unlock()

	return tmpl, err
}

// Eval compiles src if needed and evaluates it.
func (c *Cache) Eval(src string, scope Scope) (any, error) {
	tmpl, err := c.Get(src)
	if err != nil {
		return nil, err
	}
	return tmpl.Eval(scope)
}

// EvalString compiles src if needed and renders the result as text.
func (c *Cache) EvalString(src string, scope Scope) (string, error) {
	tmpl, err := c.Get(src)
	if err != nil {
		return "", err
	}
	return tmpl.EvalString(scope)
}

// EvalURL compiles src if needed and renders it as a URL. See [Template.EvalURL].
func (c *Cache) EvalURL(src string, scope Scope) (string, error) {
	tmpl, err := c.Get(src)
	if err != nil {
		return "", err
	}
	return tmpl.EvalURL(scope)
}

// EvalBool compiles src if needed and evaluates it as a condition.
//
// An omitted expression is false, which is what lets a caller write
// cache.EvalBool(string(r.Disabled), scope) without checking for emptiness
// first.
func (c *Cache) EvalBool(src string, scope Scope) (bool, error) {
	if src == "" {
		return false, nil
	}
	tmpl, err := c.Get(src)
	if err != nil {
		return false, err
	}
	return tmpl.EvalBool(scope)
}

// Len reports how many distinct expressions have been compiled.
func (c *Cache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}
