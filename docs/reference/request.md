---
title: Request files
description: Look up the fields in a request file and the values each expression can read.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/request
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner

  status: stable

  aliases: [request, requests, send, response, poll, output, meta, input, http, async, disabled]
  prev: ./klyft-toml.md
  next: ./view.md
---

# Request files

A request in `requests/<id>.toml` accepts declared inputs, makes an HTTP call and returns named outputs. See [Skiff’s deploy request](../../examples/skiff/requests/deploy.toml) for a complete file and [wiring](../concepts/wiring.md) for how IDs resolve.

## Scope at each phase

| Phase | Available in scope | Not available |
| --- | --- | --- |
| `[input]` `default` | Local constants, `global`, earlier inputs in order | Later inputs, `credential`, `response`, `http_status`, `poll` |
| `disabled` | Local constants, `global`, resolved inputs | `credential`, `response`, `http_status`, `poll` |
| `[send]` (`path`, `header`, `query`, `body`) | Local constants, `global`, resolved inputs, `credential` (only when `path` stays on `api.base_url`) | `response`, `http_status`, `poll` |
| `[response]` (`success`, `error`) | Local constants, `global`, resolved inputs, `response`, `http_status` | `credential`, `poll` (`error` also rejects secret elements) |
| `[poll.input]` and `[poll.send]` | Local constants, `global`, resolved inputs, `response`, `http_status` (plus `credential` in `[poll.send]` on `api.base_url`) | `poll` |
| `[poll]` (`until`, `success`, `error`) | Local constants, `global`, resolved inputs, `response`, `http_status`, `poll` | `credential` (`error` also rejects secret elements) |
| `[output]` | Local constants, `global`, resolved inputs, `response`, `http_status` (plus `poll` if declared) | `credential` |
| `[meta]` | Local constants, `global`, resolved inputs, `response`, `http_status` (plus `poll` if declared) | `credential`, secret elements |

## `[input]`

Declares accepted inputs, resolved in declaration order. Referencing a later input in `default` fails verification.

```toml title="requests/list-releases.toml"
[constants]
format = "json"

[input]
project = { required = true }
limit = { default = 50 }
region = { env = "DEPLOY_REGION", default = "eu" }
```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `required` | boolean | `false` | Callers must wire a source unless `env` or a non-empty `default` is set. Empty or `nil` at runtime skips collection requests (forms/views) and fails submits. |
| `env` | string | none | Environment variable read when omitted by the caller. Falls through to `default` if unset, or fails if required with no fallback. |
| `default` | literal or expression | none | Fallback when neither caller nor `env` supplies a value. |

An explicit input expression takes precedence over a value passed in the URL. If neither is present, klyft tries `env`, then `default`.

Names cannot be `global`, `credential`, `poll`, `response`, or `http_status`. Reusing a `[[credential]]` `env` variable warns because inputs bypass credential forwarding and redaction.

!!! note "Empty values from buttons versus submits"
    View buttons omit wired inputs that render empty, letting the request fall back to `default`. A `[[submit]]` block passes the empty string as the user's answer.

## `[send]`

`[send].timeout` limits one HTTP call. If the API returns a job ID, `[poll].timeout` limits how long klyft waits for the job.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `method` | string | `GET` | HTTP method. |
| `path` | expression | required | Relative path joined onto `api.base_url`, or an absolute URL with a scheme. |
| `timeout` | duration | `api.timeout`, else `30s` | Positive Go duration bounding this HTTP call. |
| `tls_verify` | boolean | `api.tls_verify`, else `true` | Override upstream TLS certificate checks for this call. |
| `credential` | list of strings | base-URL rule | Override which credentials from [klyft.toml](./klyft-toml.md) attach. |

Subtables set headers, query parameters, and the JSON body.

```toml title="requests/create-release.toml"
[send.header]
X-Request-Source = "klyft"

[send.query]
limit = "{{ limit }}"

[send.body]
full = true               # (1)!
name = "{{ service }}"    # (2)!
```

1. Plain TOML values keep their type in JSON.
2. Lone expressions preserve their evaluated type. See [Expressions](../concepts/expressions.md).

In `[send.header]` and `[send.query]`, `nil` values are omitted. `[send.body]` encodes as a JSON object and sets `Content-Type: application/json` unless overridden in `[send.header]` (like `application/merge-patch+json`).

### Path escaping and redirects

With mixed text and expressions, `send.path` percent-escapes expressions as path segments before `?` or query values after `?`. Path segments of `""`, `.`, or `..` fail. A lone expression (`"{{ next_url }}"`) passes unescaped as the full URL.

klyft follows up to 9 redirects (10 requests total), refusing cross-host redirects and `https` to `http` downgrades while allowing same-host `http` to `https` upgrades.

### `send.credential`

Omitted, all global credentials attach only on `api.base_url`'s scheme and host. `credential = []` sends none. Naming credentials sends them to any host.

!!! danger "Explicit credentials and dynamic hosts"
    Naming credentials skips the `api.base_url` host check. Verification rejects `send.credential` names with an expression in the URL scheme or authority (host, port, userinfo). Without `send.credential`, dynamic hosts warn and withhold credentials from foreign origins.

    A credential's `value` wrapper sees all credentials, so naming one sends whatever its wrapper reads. Empty rendered values are omitted.

See [Credentials](../concepts/credentials.md).

## `[response]`

Evaluates the initial HTTP response before polling.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `success` | expression | `http_status >= 200 && http_status < 400` | Whether the call succeeded (useful for `200` responses with body error fields). |
| `error` | expression | shortened response body | Run panel message when `success` is false. |

```toml title="requests/create-release.toml"
[response]
success = "{{ response.ok == true }}"
error = "{{ join(response.errors, ', ') }}"
```

klyft reads up to 32 MiB. Single JSON values parse into `response` (keeping exact 64-bit integers beyond IEEE 754 safe range). Non-JSON bodies stay strings. HTTP status stays in `http_status`.

If `response.error` is omitted, fails, or renders empty, the run panel shows the status and raw body truncated to 300 characters. Because run errors enter browser history, verification rejects `response.error` reading secret form elements directly or indirectly.

## `[poll]`

After the initial call succeeds, klyft polls with either `use` or `[poll.send]`. Combining both fails verification.

=== "Standalone request"
    ```toml title="requests/deploy.toml"
    [poll]
    use = "./task-status"
    interval = "2s"
    timeout = "180s"
    until = "{{ poll.state == 'finished' }}"
    success = "{{ poll.ok }}"

    [poll.input]
    task = "{{ response.data.task }}"
    ```

=== "Inline request"
    Inline polls can read the outer inputs, `response` and `http_status` directly.

    ```toml title="requests/deploy.toml"
    [poll]
    interval = "2s"
    until = "{{ poll.response.data.state == 'finished' }}"
    success = "{{ poll.response.data.ok }}"

    [poll.send]
    path = "/tasks/{{ response.data.task }}"
    ```

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `use` | request ID | none | Standalone request per attempt. Cannot target itself or another polling request. |
| `pass` | list of names | none | Wires each named scope variable to the same-named input on `use`. |
| `input` | table of expressions | none | Maps `use` inputs to expressions (initial `response` and `http_status` in scope). |
| `send` | `[send]` table | none | Inline HTTP call instead of `use`. |
| `interval` | duration | `2s` | Wait between attempts (minimum `1ms`). |
| `timeout` | duration | `5m` | Total wait before outcome `timed out`. Does not cancel upstream work. |
| `until` | expression | required | Stops polling once truthy. |
| `success` | expression | `true` | Decides success or failure once `until` is truthy. |
| `error` | expression | generic failure text | Message when `poll.success` is false. Rejects secret form elements. |

In `until`, `success`, `error`, `[output]`, and `[meta]`, `poll` holds the latest attempt's outputs (for `use`) plus `poll.response` and `poll.http_status`, while `response` and `http_status` keep the initial call's. Referencing `poll` without `[poll]` fails verification.

!!! danger "Poll with a read-only request"
    Poll targets run repeatedly until `until` is truthy or `timeout` expires. Point `use` or `[poll.send]` at a read-only endpoint.

After consecutive failed attempts, klyft doubles the delay up to `30s`, never going below `interval`. A successful response resets the delay.

See [Poll a long operation](../how-to/poll-a-long-operation.md).

## `[output]`

Exports named expressions to the caller after the request succeeds (and polling finishes). Unlisted values stay local.

```toml title="requests/task-status.toml"
[output]
state = "{{ response.data.state }}"
ok = "{{ response.data.ok }}"
```

- Names cannot be `global`, `credential`, `poll`, `response`, or `http_status`.
- Any failed expression ends the request with outcome `error` and exports nothing.
- `nil` is not an error. It exports nothing and leaves any earlier value for that name unchanged.
- Values matching secret credentials scrub to `[redacted]`.

## `[meta]`

Optional labels for the [run panel](../concepts/runs.md).

```toml title="requests/deploy.toml"
[meta]
title = "Deploy {{ service }} {{ version }} to {{ environment }}"   # (1)!
Project = "{{ project }}"                                          # (2)!
```

1. Reserved `title` labels the run row, falling back to the request ID if omitted or failed.
2. Other keys become detail rows in declaration order.

Renders before send (from inputs), after the initial response, and after polling. Failed or empty entries drop silently.

!!! danger "`[meta]` cannot read credentials or secret fields"
    Metadata goes to browser run history. Verification rejects reading `credential` or secret form elements here.

## `[constants]` and `disabled`

Local `[constants]` holds literal TOML values (no `{{ }}`), read directly by name and protected from input shadowing.

When top-level `disabled` is truthy, klyft skips the call (outcome `skipped`) and exports nothing.

```toml title="requests/list-releases.toml"
disabled = "{{ project == '' }}"
```

If a required input is missing, a `disabled` expression reading only local constants and `global` still skips cleanly. Reading the missing input keeps missing-input handling.
