# klyft

A web UI for your API, described in TOML instead of written in code.

klyft is one self-hosted Go binary. You point it at an HTTP API, describe that
API in config files, and get a usable interface for it: dashboards that show
what the API returns, and forms that collect input and fire requests.

It ships with no integrations and knows nothing about any particular API. That
is the point. Nobody writes code, and the config is the whole truth about what
the interface does.

> **Pre-alpha.** It runs, and the shape is settled, but nothing is stable yet.

## How this was built

The idea and the architecture are mine. The code was written by Claude Opus 5,
against tests, and reviewed by me and by other agents as it went.

I use klyft myself, so what breaks gets fixed and what is missing gets added.

## What it looks like

A request describes one HTTP call:

```toml
# requests/list-deployments.toml
[input]
project = {}

[send]
path = "/deployments"

[send.query]
project = "{{ project }}"

[output]
deployments = "{{ response.data }}"
```

A view displays what it returned:

```toml
# views/deployments.toml
title = "Deployments"
refresh = "30s"

[[request]]
use = "list-deployments"

[[widget]]
type = "stat"
label = "Live"
span = 4
value = "{{ len(filter(deployments, .status == 'live')) }}"

[[widget]]
type = "table"
source = "{{ deployments }}"
empty = "Nothing deployed yet."

[[widget.column]]
label = "Version"
value = "{{ row.version }}"
mono = true

[[widget.column]]
label = "Status"
type = "badge"
value = "{{ row.status }}"
tone = "{{ row.status == 'live' ? 'good' : row.status == 'failed' ? 'bad' : '' }}"
```

That is a working page. There is no build step and no code.

## The idea

Four kinds of file, each declaring what it needs and what it hands back:

| Kind | What it is |
| --- | --- |
| `request` | One HTTP call. The only place klyft learns anything about an API. |
| `form` | Collects input. Controls and requests interleaved. |
| `klyft` | A task that changes something: steps, a submit, then the result it leaves. |
| `view` | Displays things. Never changes anything on its own. |

Three rules make the rest fall out:

- **Strict top to bottom.** Blocks run in the order you wrote them and affect
  only what comes after. So there are no cycles to detect and one evaluation
  pass, and a dropdown can depend on the field above it but never below.
- **Nothing is implicit.** A unit receives exactly what its call site wired into
  it. An unwired name is undefined, not inherited from whatever the caller
  happened to have lying around.
- **Everything is checkable before it runs.** Because order is fixed and every
  unit declares its interface, klyft knows the exact set of names in scope at
  any point without running anything. `klyft verify` catches a typo in an
  expression before a browser does.

## Running it

`examples/skiff` is a complete config for Skiff, an invented deployment
service, and there is a fake upstream in the repo that serves it. Together they
run with nothing installed and nothing to point at:

```bash
go run ./cmd/klyft-fakeapi          # the invented API, on :8500
go build -o klyft ./cmd/klyft
./klyft verify -config ./examples/skiff
./klyft serve  -config ./examples/skiff
```

Enter any demo username and token on Unlock. Deploy a service, then choose
**See results** to copy its deployment ID and a masked demo API key. Once you
copy or reveal the key, save it before leaving Results. The key is fictional.

Skiff is the example the reference and concept pages are written against, so
what you read there is what this config does. The tutorial deliberately points
at the GitHub API instead, so it needs nothing running at all.

For a real install, `klyft install` writes a systemd unit and a service account,
and `klyft apply` reloads a running instance only if the new config validates.

## Documentation

`docs/` holds the full guide: a tutorial that builds a dashboard from an empty
directory, the concepts worth understanding once, and a reference for every
block and field.

Start with [what klyft is](docs/concepts/overview.md), or go straight to
[your first klyft](docs/tutorial/overview.md).

## What it will not do

- **No database.** The upstream API is the only source of truth. Nothing but a
  pid file is written to disk.
- **No background jobs.** The only recurring work is polling an operation that
  is still running and refreshing a view that asked for it. Both stop on their
  own.
- **No client-side logic.** Every expression is evaluated on the server. The
  browser posts a change and swaps in the HTML that comes back.
- **No authorization of its own.** klyft enforces nothing the API does not
  already enforce, and shows upstream errors in the upstream's own words. Give
  an instance a token scoped to what it actually needs, and put it behind
  whatever protects your other internal services.

## Built with

Go, [htmx](https://htmx.org), [Tailwind](https://tailwindcss.com),
[expr-lang](https://expr-lang.org), and [Lucide](https://lucide.dev). The
interface is [shadcn](https://shadcn-svelte.com)'s design system, reimplemented
server-side, so a theme built in their picker transfers by copying the words
into a `[theme]` block.

Single static binary, no cgo, nothing to install alongside it.

## License

Apache-2.0. See [LICENSE](LICENSE).
