---
title: Request files
description: "Every block and field of a request file: the input interface, what goes over the wire, polling for slow operations, the values it hands back, and the meta block that names a run."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/request
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 12m

  status: stable

  aliases: [request, requests, send, poll, output, meta, input, http, async]

  prev: ../concepts/runs.md
  next: ./form.md
---

# Request files

!!! info "In one line"
    One HTTP call with a declared interface: `[input]` in, `[send]` over the wire, `[output]` back out.

A request lives in `requests/<id>.toml`, and the filename is its id. Requests are the only place klyft learns anything about an API, and they are reusable: the same file can serve a form, a view, a klyft's submit, and another request's poll block.

```toml title="requests/deploy.toml"
[input]
project = { required = true }
environment = { required = true }
version = { required = true }

[send]
method = "POST"
path = "/deployments"

[send.body]
project = "{{ project }}"
environment = "{{ environment }}"
version = "{{ version }}"

[send.poll]
use = "task-status"
until = "{{ poll.state == 'finished' }}"
success = "{{ poll.ok }}"

[send.poll.input]
task = "{{ response.data.task }}"

[output]
task = "{{ response.data.task }}"

[meta]
title = "Deploy {{ version }} to {{ environment }}"
```

## `[input]`

Declares what the request needs. Each entry is a table of options; all four are optional, and a bare `{}` declares a name with no constraints.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `required` | boolean | The request cannot run without a value. Unwired at a call site is a load error, unless the input answers itself with `default`, `value` or `env`. A value that resolves to nothing at run time skips the request; a `required` input whose `env` variable is unset and which declares no `default` ends the run with `error`, since nothing could later supply it. |
| `default` | any | Used when the caller omits one. |
| `env` | string | Read from the process environment at run time. Keeps a secret out of the config file. An unset variable falls through to `default`; with no default, a `required` input ends the run with `error` and any other resolves to an empty string. |
| `value` | any | Fixed to a constant. The caller has no say. |

```toml
[input]
project = { required = true }
limit = { default = 50 }
token = { env = "SERVICE_TOKEN" }
format = { value = "json" }
```

Values arrive from the call site, which maps its own names onto these. Nothing is inherited from a surrounding scope; see [Wiring and scope](../concepts/wiring.md).

`default` and `value` are expressions like any other, so they are compiled and scope-checked at load. They are resolved in name order, and each one sees the inputs settled before it and not itself, which is the order klyft checks them in.

They are also the one place scope-checked more narrowly than the rest of the file: an `[input]` naming a credential is a load error. An `[output]` may read an input, so a token reaching one here would leave through the caller's scope and onto the page.

Setting both `env` and `value` on one input is a load error: a fixed value can never be overridden, so the environment would be read and discarded.

An input may not take a name a request's own scope already holds. `credential`, `poll`, `response` and `http_status` are reserved, because an input holding one shadows the thing itself: an input called `credential` breaks the credential's own `value` expression, and one called `response` hides the body an `[output]` reads. `row` and `index` exist only inside a table's columns, so a request may declare either, which is what lets a row button wire `index = "{{ index }}"` into one.

!!! warning "Precedence when more than one applies"
    A fixed `value` always wins, then whatever the caller wired, then `env`, then `default`. An input none of those reaches is undefined; nothing is taken from the caller's scope by name.

!!! note "A button's wiring that renders to nothing is not wired at all"
    One exception, and it is worth knowing because the same line means two things depending on where it is written. A **button** drops any wiring that renders empty, so the input falls through to its `default`. A **klyft's `[[submit]]`** sends the empty string, because a field the reader left blank is their answer.

    The reason is the table: a row that lacks the field a column wires is the ordinary way a button's wiring comes out empty, and sending `""` there would submit a value nobody chose. So `chosen = "{{ note }}"` with `note` empty sends `default` from a button and `""` from a submit.

## `[send]`

The only part of a request that touches the network.

| Field | Type | Default | Meaning |
| ------------ | -------- | ------- | ------- |
| `method` | string | `GET` | The HTTP method. |
| `path` | expression | required | Absolute when it carries a scheme, otherwise relative to `base_url`. Expression results are escaped; see below. |
| `timeout` | duration | the global `api.timeout`, else 30s | Bounds this single HTTP call. |
| `tls_verify` | boolean | the global setting | Overrides certificate checking for this request. |
| `credential` | list of names | see below | Which credentials attach. |
| `success` | expression | a 2xx or 3xx status | Whether the response counts as working. |
| `error` | expression | see below | Which part of a failed response to show. |

And three tables of values:

```toml
[send.header]
X-Request-Source = "klyft"

[send.query]
limit = "{{ limit }}"

[send.body]
full = true              # (1)!
name = "{{ subdomain }}"  # (2)!
```

1. A plain TOML value keeps its type. This reaches the API as a JSON boolean.
2. A lone expression keeps whatever type it evaluated to. See [Expressions](../concepts/expressions.md#a-lone-expression-keeps-its-type).

A body is always encoded as JSON. There is no form-encoded option; an API that wants form encoding takes it in `[send.query]` instead.

The media type defaults to `application/json` and is yours to change: name `Content-Type` in `[send.header]` and that is what goes on the wire. Which JSON media type a body is belongs to the API, so `application/merge-patch+json`, `application/json-patch+json` and any `application/vnd.*+json` all reach it as written. The encoding is the same either way.

!!! note "What an expression in a path may become"
    Each expression result is escaped for where it lands: as a path segment before the `?`, and as a query value after it. So a value with a slash or a space in it addresses the resource you named rather than a different one.

    Three results are refused in a path segment, and the request fails: an empty string, `.`, and `..`. After the `?` those are ordinary query values and are sent as written. Escaping cannot help, since `%2E` decodes back to a dot and a server resolving `..` reaches an endpoint the config never named. An empty segment disappears on any proxy that merges slashes.

    A path that is nothing but one expression is passed through unescaped, because then it is the whole URL rather than a piece of one.

### `success`

Defaults to a status of at least 200 and below 400, which is almost always right and almost never written. It exists for APIs that answer `200` with an error in the body:

```toml
[send]
success = "{{ response.ok == true }}"
```

It sees the request's inputs and the response, and no credential: klyft builds that scope without one, so naming it is a load error rather than an empty value at run time.

### `error`

What the run panel shows when `success` is false. It sees the same scope, so it reads the failed body:

```toml
[send]
error = "{{ join(response.errors, '; ') }}"
```

!!! warning "Without it, the run panel shows the whole body"
    Which part of a failure is worth reading is knowable only from your API, so klyft does not go looking: it shows what came back, shortened to fit. For a body that is one clear sentence that is usually right, and for a page of HTML from a gateway it is a wall of markup. Say here which part means something and that is what a reader sees.

### `credential`

Omit it and the default rule applies: credentials attach only to requests resolving against the base URL, so an absolute URL to another host receives none. `credential = []` sends none explicitly, and a list of names sends exactly those. See [Credentials](../concepts/credentials.md#a-credential-cannot-walk-to-another-host).

!!! danger "Naming credentials opts out of the base URL rule"
    A named credential is sent wherever the path resolves to. That is the point, and it is fine when you wrote the host down. It is refused at load when the path picks its host with an expression, because then a value decided at run time chooses where the token goes.

    Without a credential list the same path is only a warning: klyft still withholds the token, so what is at stake is which host it fetches from rather than what it hands over.

    Naming one can send two. A credential's `value` is rendered with every credential in scope, so a named credential carries whatever its wrapper reads. klyft sends what the file says and does not report it: which credentials a request carries is decided here, and klyft does not render something other than what you wrote.

    A credential klyft holds no value for still attaches whatever its `value` renders to. An unset `env` variable does not stop the header being sent, it only empties the part of it that came from that variable, so a wrapper reading something else still sends that something else. Only a value that renders to nothing at all is dropped.

## `[send.poll]`

Present it and the request is asynchronous; absent and it is not. There is no separate flag, so a boolean and a block can never contradict each other.

| Field | Type | Default | Meaning |
| ---------- | ---------- | ------- | ------- |
| `use` | request id | required | The request to poll with. Make it a read; see below. |
| `input` | table | | Wires that request's inputs, with the outer response in scope. |
| `interval` | duration | 2s | The wait between polls. Anything under a millisecond is raised to one. |
| `timeout` | duration | 5m | How long klyft keeps waiting. |
| `until` | expression | required | When polling stops. |
| `success` | expression | | Whether the finished operation worked. |
| `error` | expression | | The message shown when `success` is false. |

!!! danger "Point it at a read"
    Polling asks whether an operation has finished, over and over, so a request that changes something does it on every attempt, at `interval` until `timeout`.

    klyft does not check this and cannot: the method is no guide to what a request does, since a `GET` deletes things in plenty of APIs. What `use` names is yours to get right.

    A `use` naming the request it sits in *is* refused, because that never terminates whatever it does.

Inside `until`, `success` and `error`, the name `poll` holds the most recent poll attempt: every output the polled request declared, plus `poll.response` for its parsed body and `poll.http_status` for the HTTP status of that attempt.

??? note "Why one mechanism covers every async API"
    Asynchronous APIs look different but differ only in *where* you poll and *how* you know it finished:

    - a job id checked at a dedicated endpoint,
    - a status URL handed back in a header,
    - re-reading the resource until its own status field says ready.

    All three are the same shape: point `use` at a request and wire its inputs from the first response. That is why there is no `async = true`, no callback registry, and no second kind of request.

!!! note "A redirect chain is cut off at the tenth request"
    klyft makes at most ten requests in one chain, so the ninth redirect is the last one followed. The same cap Go applies by default. An upstream redirecting to itself would otherwise turn one request into thousands, all carrying the credential, bounded only by the send timeout. See [Credentials](../concepts/credentials.md) for the two redirects klyft refuses outright.

!!! warning "`timeout` here is not `send.timeout`"
    `send.timeout` bounds one HTTP call. `send.poll.timeout` bounds the whole wait. Reaching the poll timeout produces the `timed out` outcome, which does not cancel anything upstream.

    An attempt that never answers, because it exceeded the polled request's own `send.timeout` or the upstream was briefly unreachable, does not end the wait. Consecutive failures are spaced further apart, up to 30s, and never closer together than `interval`. If the wait runs out and nothing ever answered, the outcome says so.

## `[output]`

Names the values this request contributes to the caller's state. Everything not named here stays local, including the raw response.

```toml
[output]
projects = "{{ map(response.data, .id) }}"
count = "{{ len(response.data) }}"
```

The name `response` holds the parsed body. It is available here, in `[meta]`, in `success` and `error`, and throughout the poll block, both its `[input]` wiring and its conditions.

!!! note "The HTTP status is `http_status`, beside the body and never inside it"
    `response` holds what your API sent and nothing else, so `{{ response.status }}` is your own field if you have one and undefined if you do not. klyft writes no name into it.

    The status of the call is `{{ http_status }}`, alongside `response` wherever that is available. It reads the same whatever came back, including a top-level array, a bare scalar, or a page of HTML, none of which have anywhere to hold a name.

    Spelled out rather than `status` because that is the obvious name for one of your own outputs, and for what a status endpoint returns. It is yours; this one is klyft's.

!!! note "An output that will not evaluate fails the request"
    It ends with the `error` outcome and contributes none of its outputs, not the ones that happened to be reached before the bad one.

!!! note "An output that resolves to nothing is not an error"
    It contributes nothing under that name, so the name is left as it was. Usually that means unset, and the problem surfaces where the value is used, which is where it means something.

    Worth knowing when two blocks declare the same name: the second resolving to nothing does not clear it, it leaves the first one's value standing. Blocks are merged, and a block that produced nothing has nothing to merge.

## `[meta]`

Optional. Describes a run in human terms for the [run panel](../concepts/runs.md).

```toml
[meta]
title = "Deploy {{ version }}"      # (1)!
Environment = "{{ environment }}"
Task = "{{ response.data.task }}"   # (2)!
```

1. `title` is the one reserved key. It labels the run's row.
2. Any other key becomes a detail, shown when the run is opened, in the order you wrote them.

Meta is rendered twice, once from the request's inputs before anything is sent and once with the response in scope, so a title built from inputs alone is on screen while the run is still going. A pair that will not evaluate, or that renders empty, is dropped rather than failing the run.

!!! danger "Meta may not read a credential"
    It leaves the server, travels to the browser, and is kept in its storage. A credential named here would outlive the run, so klyft refuses at load.

## `disabled`

A top-level expression. When it evaluates true the request is skipped entirely and produces no outputs.

```toml
disabled = "{{ project == '' }}"
```

It reads the request's own inputs, after they have resolved, so a condition may be written against a `default`, an `env` or a fixed `value` as well as against what the caller wired. It may not read a credential: nothing about which token is attached is in scope here, the same as in `[input]`, `success` and `[output]`.

Being skipped is not a failure. The chain runs end to end and the blocks below simply render with nothing.

## Full field list

??? info "Every field on a request, in one place"
    | Path | Type |
    | ---- | ---- |
    | `disabled` | expression |
    | `input.<name>.required` | boolean |
    | `input.<name>.default` | any |
    | `input.<name>.env` | string |
    | `input.<name>.value` | any |
    | `send.method` | string |
    | `send.path` | expression |
    | `send.timeout` | duration |
    | `send.tls_verify` | boolean |
    | `send.credential` | list of strings |
    | `send.success` | expression |
    | `send.error` | expression |
    | `send.header.<name>` | value |
    | `send.query.<name>` | value |
    | `send.body.<name>` | value |
    | `send.poll.use` | request id |
    | `send.poll.input.<name>` | expression |
    | `send.poll.interval` | duration |
    | `send.poll.timeout` | duration |
    | `send.poll.until` | expression |
    | `send.poll.success` | expression |
    | `send.poll.error` | expression |
    | `output.<name>` | expression |
    | `meta.title` | expression |
    | `meta.<name>` | expression |

## See also

- [Polling a long operation](../how-to/poll-a-long-operation.md), a worked example of `[send.poll]`.
- [Wiring and scope](../concepts/wiring.md), for how call sites supply `[input]`.
- [Expressions](../concepts/expressions.md), for what goes between the braces.
