---
title: klyft.toml
description: Find the project settings for your API, server, credentials, navigation and theme.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/klyft-toml
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner

  status: stable

  aliases: [klyft.toml, global config, api, base_url, sidebar, theme, port, credential, constants]
  prev: ./cli.md
  next: ./request.md
---

# klyft.toml

Keep `klyft.toml` at the project root. Key names are case-sensitive.

- skiff
  - **klyft.toml** # project settings
  - forms/
  - klyfts/
  - requests/
  - views/

{ .tree }

See the [Skiff project file](../../examples/skiff/klyft.toml) for a complete example.

## Core and `[constants]`

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `title` | string | `klyft` | Name shown in the browser tab and sidebar header. |
| `constants` | table | none | Literal TOML values exposed everywhere as `global.<key>`. |

Values allow strings, numbers, booleans, arrays, or nested tables (no `{{ }}` expressions), keeping key case.

```toml title="klyft.toml"
[constants.tones]
live = "good"
building = "warn"
"rolling back" = "warn"
failed = "bad"
```

Read as `global.tones[row.status]`. Unknown literal `global` keys fail verification, while computed lookups resolve at runtime. Unit files can declare local `[constants]` read without `global.`, which inputs, elements, compute entries, and outputs cannot shadow. `global` is reserved.

## `[server]`

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `bind` | string | `127.0.0.1` | Listen address. |
| `port` | integer | `55938` | Listen port (`1` to `65535`). `0` or out-of-range fails verification. Override per run with `klyft serve --port`. |

When listening on loopback, klyft rejects requests with a non-loopback `Host`. Other addresses, such as `0.0.0.0`, turn off that check and trigger a startup warning.

!!! danger "Reaching the port reaches your upstream API"
    klyft has no accounts or authorization, and `env`-only projects show no **Unlock** screen. Put an authenticating reverse proxy before any non-loopback `bind`. See [Credentials](../concepts/credentials.md).

## `[api]`

```toml title="klyft.toml"
[api]
base_url = "http://127.0.0.1:8500/v1"
timeout = "10s"
```

A request with `path = "/deployments"` calls `http://127.0.0.1:8500/v1/deployments`. The leading slash keeps the `/v1` prefix.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `base_url` | string | none | Base URL (`scheme://host[:port][/path]`) for relative `send.path` values. |
| `tls_verify` | boolean | `true` | Verify upstream TLS certificates. Overridable via `send.tls_verify`. |
| `timeout` | duration | `30s` | Positive Go duration (`"10s"`, `"1m30s"`) per HTTP call. `"0s"` or negative fails verification. Overridable via `send.timeout`. |

`base_url` is optional if every request uses an absolute URL or expression-led `send.path`. Relative paths without `base_url` fail verification.

!!! warning "`base_url` allows scheme, host, and path only"
    Query strings and fragments in `base_url` fail verification because requests never send them. Use a `[[credential]]` with `attach = "query"` for query API keys.

Setting `tls_verify = false` under `[api]` disables certificate checks for all requests that inherit it. Keep verification enabled for normal use.

## `[[credential]]`

Declare one block per unique `name` with `input = true` or `env` (never both). Unlock prompts for `input = true` credentials in order (all required) and hides `env` ones.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `name` | string | required | Unique ID, read as `credential.<name>`. |
| `input` | boolean | `false` | Prompt on first use. Mutually exclusive with `env`. |
| `type` | string | `secret` | Only with `input = true`. Either `secret` (masked, subject to [redaction rules](../concepts/credentials.md)) or `text` (visible, allowed in API data and result rows). |
| `env` | string | none | Environment variable to read. Mutually exclusive with `input = true`. |
| `label` | string | none | Unlock field label. |
| `help` | string | none | Unlock field placeholder. |
| `attach` | string | required | Attachment target (`header`, `cookie`, or `query`). |
| `header` | string | required for `header` | HTTP header name. |
| `cookie` | string | required for `cookie` | Cookie name appended to `Cookie`. |
| `query` | string | required for `query` | Query parameter name. |
| `value` | expression | raw value | Expression for the value to send. Can read `credential` and `global`. Omit to send the original value. |

=== "Bearer header"
    ```toml title="klyft.toml"
    [[credential]]
    name = "skiff_token"
    input = true
    type = "secret"
    label = "API token"
    attach = "header"
    header = "Authorization"
    value = "Bearer {{ credential.skiff_token }}"
    ```

=== "Custom header scheme"
    ```toml title="klyft.toml"
    [[credential]]
    name = "token"
    input = true
    label = "API token"
    attach = "header"
    header = "Authorization"
    value = "Token={{ credential.token }}"
    ```

=== "Query parameter"
    ```toml title="klyft.toml"
    [[credential]]
    name = "key"
    env = "API_KEY"
    attach = "query"
    query = "api_key"
    value = "{{ credential.key }}"
    ```

Prompted credentials support Unicode in `HttpOnly`, `SameSite=Strict` cookies (`Secure` over TLS). By default they attach only on `api.base_url`. Override via `send.credential` in [Request files](./request.md), and see [Credentials](../concepts/credentials.md) for forwarding and redaction.

## `[[sidebar]]`

Each block adds one navigation row. Use one target (`view` or `klyft`) or set `divider = true`. A divider ignores `view`, `klyft` and `name` with a warning. An empty sidebar also produces a warning.

```toml title="klyft.toml"
[[sidebar]]
name = "Deployments"
view = "deployments"

[[sidebar]]
name = "Deploy"
klyft = "deploy"
```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `name` | string | none | Row label. |
| `icon` | string | none | [Lucide](https://lucide.dev/icons) icon name. Unknown names warn and render a fallback box. |
| `view` | view ID | none | Target view ID (strips leading `./`). |
| `klyft` | klyft ID | none | Target klyft ID (strips leading `./`). Cannot target a klyft with required inputs lacking `default` or `env`. |
| `divider` | boolean | `false` | Horizontal separator instead of a link. |

## `[theme]`

Restyles klyft with [shadcn](https://shadcn-svelte.com) palettes and radii. Built-in light and dark modes follow the visitor's toggle. Status tokens (`good`, `warn`, `bad`) stay fixed.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `base_color` | string | `zinc` | Neutral palette (backgrounds, borders, muted text). |
| `accent` | string | `blue` | Accent palette and chart ramp. |
| `radius` | string | `small` | Corner radius scale. |
| `preset` | string | none | Local shadcn preset code (v1 `a...` or v2 `b...`), no network calls. Explicit fields override it. |

| Setting | Available values |
| --- | --- |
| `base_color` | `neutral`, `stone`, `zinc`, `mauve`, `olive`, `mist`, `taupe` |
| `accent` | `neutral`, `stone`, `zinc`, `amber`, `blue`, `cyan`, `emerald`, `fuchsia`, `green`, `indigo`, `lime`, `orange`, `pink`, `purple`, `red`, `rose`, `sky`, `teal`, `violet`, `yellow`, `mauve`, `olive`, `mist`, `taupe` |
| `radius` | `none` (`0rem`, flattens all derived radii to `0px`), `small` (`0.45rem`), `default` (`0.5rem`), `medium` (`0.625rem`), `large` (`0.875rem`) |

Unsupported non-default preset fields (`style`, `font`, `font_heading`, `icon_library`, `chart_color`) warn and are ignored.

```toml title="klyft.toml"
[theme]
preset = "bfDCFCGh6"
radius = "none"   # (1)!
```

1. Explicit fields override the preset.

See [Change the theme](../how-to/theme.md).
