// Package web renders klyft's HTML.
//
// Everything the browser needs is embedded in the binary. A klyft may run on a
// network segment with no route out, so nothing is fetched from a CDN and there
// is no build step at deploy time: the CSS is committed, htmx is vendored, and
// icons are shape data in Go.
package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
)

//go:embed assets/app.css assets/app.js assets/links.js assets/results.js assets/htmx.min.js
var assetFS embed.FS

//go:embed templates/*.gohtml
var templateFS embed.FS

// AssetPrefix is where assets are served from.
const AssetPrefix = "/_/"

// Asset returns an embedded asset's bytes.
//
// For the checks that read the script from another package: several names the
// browser spells by hand have to match a Go constant, and nothing but reading
// the file can confirm that.
func Asset(name string) ([]byte, error) {
	return assetFS.ReadFile(path.Join("assets", name))
}

// assetVersions maps an asset name to a short content hash, computed once.
//
// The hash goes in the URL so a browser can cache assets forever and still pick
// up a new build immediately. Without it, a config author who upgrades klyft
// sees the old stylesheet until they hard-refresh, which looks like klyft is
// broken rather than cached.
var assetVersions = sync.OnceValue(func() map[string]string {
	out := make(map[string]string)

	entries, err := fs.ReadDir(assetFS, "assets")
	if err != nil {
		return out
	}
	for _, e := range entries {
		data, err := assetFS.ReadFile(path.Join("assets", e.Name()))
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		out[e.Name()] = hex.EncodeToString(sum[:])[:12]
	}
	return out
})

// AssetURL returns the versioned path for an embedded asset.
func AssetURL(name string) string {
	if v, ok := assetVersions()[name]; ok {
		return AssetPrefix + v + "/" + name
	}
	return AssetPrefix + name
}

// AssetHandler serves the embedded assets.
//
// The version segment is stripped rather than checked: it exists to bust caches,
// not to authorise, and a stale URL should still serve the current file rather
// than 404 for someone with an old page open.
func AssetHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, AssetPrefix)
		if i := strings.Index(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		// path.Base keeps a crafted path from walking out of the embedded FS,
		// which cannot escape anyway but should not be relied on quietly.
		name = path.Base(name)

		data, err := assetFS.ReadFile(path.Join("assets", name))
		if err != nil {
			http.NotFound(w, r)
			return
		}

		switch path.Ext(name) {
		case ".css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
		case ".js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
		}

		// Safe to cache forever because the URL carries a content hash.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")

		// The taint analysis follows the request path into this write, but the
		// path only ever selects a key: anything not embedded at build time has
		// already 404'd above, so data is compiled-in bytes.
		//nolint:gosec // G705: data comes from embed.FS, never from the request
		if _, err := w.Write(data); err != nil {
			return
		}
	})
}
