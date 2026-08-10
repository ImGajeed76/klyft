---
title: View files
description: "Dashboards that display what an API returns: eight widgets including charts, a twelve-column span layout that wraps in document order, and buttons that fire a request or open a klyft."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/view
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 11m

  status: stable

  aliases: [view, views, widget, widgets, dashboard, table, stat, badge, span, refresh, progress, bar, sparkline, chart, graph]

  prev: ./klyft.md
  next: ./klyft-toml.md
---

# View files

!!! info "In one line"
    Requests and widgets interleaved, laid out across twelve columns, refreshed only if you ask.

A view lives in `views/<id>.toml`. It displays things and never changes anything on its own. Structurally it is the same as a form: an ordered sequence where each block affects only what comes below.

```toml title="views/deployments.toml"
title = "Deployments"
icon = "layers"
refresh = "30s"

[[request]]
use = "list-deployments"

[[widget]]
type = "stat"
label = "Live"
span = 3
value = "{{ len(filter(deployments, .status == 'live')) }}"

[[widget]]
type = "table"
label = "Deployments"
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
tone = "{{ row.status == 'live' ? 'good' : row.status == 'failed' ? 'bad' : 'neutral' }}"
```

## Top-level fields

| Field | Type | Default | Meaning |
| --------- | -------- | ------- | ------- |
| `title` | string | the id | The page heading and sidebar name. |
| `icon` | string | none | A [Lucide](https://lucide.dev/icons) name. |
| `refresh` | duration | off | Re-run the view's chain on a timer. Shorter than a millisecond is refused at load: a refresh re-runs every request in the view, from every open tab. |

!!! warning "`refresh` generates traffic for as long as the tab is open"
    Leave it off for a reference view nobody watches. When you do set it, remember that klyft re-runs the whole chain, so prefer one request that returns everything over several small ones. Views poll only when their config asks.

## Layout

A view is twelve columns wide. Widgets flow in document order and wrap when a row fills, which is the same rule as everywhere else in klyft: a block affects what comes after it.

| `span` | Result |
| ------ | ------ |
| omitted | Full width. |
| `3` | A quarter. Four fit on a row. |
| `4` | A third. |
| `6` | A half. |
| `12` | Full width, said explicitly. |
| `0` | Read as omitted, so full width. klyft cannot tell a written zero from a missing key here. |

A widget that says nothing about its size gets a whole row, because a sliver is not the readable outcome for something you forgot to size. Below the tablet breakpoint every widget is full width regardless: three of twelve is unreadable on a phone.

`max_height` caps any widget as a CSS length. A table scrolls inside the cap; anything else is clipped by it. Omit it and the widget is as tall as its content and the page scrolls, which hides nothing.

## The eight widgets

!!! accordion
    - **`stat`**

      One number or short value, large, with a label above it.

      ```toml
      [[widget]]
      type = "stat"
      label = "Live"
      span = 3
      value = "{{ len(live) }}"
      empty = "0"
      ```

    - **`text`**

      Prose. Wraps when it runs past its span.

      ```toml
      [[widget]]
      type = "text"
      label = "Note"
      value = "{{ project }} was last deployed {{ deployed }}."
      ```

    - **`badge`**

      A status pill. `value` is the word shown; `tone` is an expression saying how it should read, and it is the config's job because klyft does not know which of your API's words means healthy.

      ```toml
      [[widget]]
      type = "badge"
      label = "Environment"
      value = "{{ environment.status }}"
      tone = "{{ environment.status == 'live' ? 'good' : 'bad' }}"
      ```

      The tones are `good`, `warn`, `bad` and `neutral`, and an omitted `tone` is neutral too.

      A `tone` written out in the file is checked at load, so `tone = "{{ 'goood' }}"` is refused rather than quietly drawing grey. One computed from a row is left alone: what it comes out as is not knowable before the data arrives. A `tone` is read by a `badge`, a `progress` and a `bar`, and setting one on any other type is a load error, since nothing else draws it.

    - **`table`**

      A list, one row per item, with declared columns. The only widget with children.

      ```toml
      [[widget]]
      type = "table"
      source = "{{ deployments }}"
      max_height = "24rem"
      empty = "Nothing deployed here."
      row_name = "{{ service }}"
      ```

      Inside a column's expressions, `row` is the current item and `index` is its position.

      `row_name` says what to call a row, and in a table only a button column reads it: a table of ten rows otherwise offers a screen reader ten buttons all announced "Roll back". Declared rather than guessed, because klyft cannot tell which of your fields a person would name a row by. Unset, a button reads only its own label.

      A `bar` and a `sparkline` read `row_name` too, for the label beside a track and the name in a tooltip. It is a load error on any other type.

    - **`progress`**

      One value against the scale it is measured on.

      ```toml
      [[widget]]
      type = "progress"
      label = "Deployment slots"
      value = "{{ used }}"
      max = "{{ limit }}"
      tone = "{{ used >= limit ? 'bad' : 'good' }}"
      ```

      `max` is required, and klyft will not assume 100. A proportion needs both numbers, and which one a value is out of is exactly the thing klyft cannot know about your API. Both are printed, because a bar at 80% beside a bare `8` does not say 8 of what.

      A value past `max` fills the track and still prints itself. klyft cannot tell deliberate overcommit from a bug, so it shows the full bar *and* the number rather than quietly correcting either.

    - **`bar`**

      One track per item, all measured against one scale.

      ```toml
      [[widget]]
      type = "bar"
      label = "Memory per service"
      source = "{{ services }}"
      row_name = "{{ service }}"
      value = "{{ memory_mb }}"
      max = "{{ memory_limit }}"
      ```

      `value` and `tone` are evaluated once per item, with `row` and `index` in scope the same as a table's columns. `max` is evaluated once against the view instead, so every row shares a scale and comparing them means something. Scaling each row to the largest value present would be klyft deciding what the numbers are out of.

      `row_name` labels the row. The scale is named once in the widget's header rather than repeated on each row.

    - **`sparkline`**

      A series as a shape.

      ```toml
      [[widget]]
      type = "sparkline"
      label = "Requests per hour"
      source = "{{ requests }}"
      value = "{{ row }}"
      row_name = "{{ 24 - index }}h ago"
      ```

      `min` and `max` are both optional here, and both mean the same thing they mean elsewhere: the ends of the scale. Left out, the line takes the range of its own data, and the high and low print underneath as the axis it does not draw.

      Declare them when you know the frame. Two projects on their own ranges look equally busy, because each fills its own box; framed to the same `min` and `max`, they compare. A reading outside a declared frame sits on the edge, the same as a value past a track's `max`, and the number beside it is still the real one.

      Deriving the range is a convenience klyft offers, not a decision it imposes. That distinction is the whole reason these are accepted rather than refused: 200 lines away, klyft refuses to take a bar's scale from "the largest value present" because that would be klyft deciding what a value is out of. A widget that chose its own range and then would not be told otherwise was the same mistake with the sign flipped.

      Pointing at the line shows the reading under the pointer, and `row_name` says what that reading *is*: a series is a list of numbers, and klyft cannot know that index 3 means three hours ago. Unset, the tooltip shows the number alone. The hover needs no JavaScript, and every point is reachable by keyboard.

    - **`button`**

      Fires one request or opens one klyft. See [Buttons](#buttons).

Every widget takes `label` and `visible`. `empty` applies to the seven that display a value, and does nothing on a button; `disabled` is the reverse, and means something only on a button. A `label` is plain text: an expression in one is refused at load, the same as a form's, because a heading that changes as you read moves the ground under you.

!!! note "A long series stops offering hover"
    Past 96 points each hover band is under a pixel wide, so pointing at one is not something a person can do. The chart still draws every point; the hover is dropped and the caption says how many there are, rather than leaving an interaction that silently does nothing.

![A view with a request sparkline being hovered, a deployment slots progress bar, and memory per service as bars](../images/charts-light.png){ .light-only }
![A view with a request sparkline being hovered, a deployment slots progress bar, and memory per service as bars](../images/charts-dark.png){ .dark-only }

The three above are one view, and it is in the example: `examples/skiff/views/usage.toml`, reading `examples/skiff/requests/project-metrics.toml`. Note what the API answers there. Every scale a chart measures against is a field in the response, not a number written into the config, so a plan change upstream moves the bars without anyone editing a file.

!!! tip "`empty` is an authored empty state"
    Shown in place of the widget's value when there is none. Without it a table falls back to a flat "Nothing to show.", and a stat to a dash, which say only that klyft has nothing rather than what the reader should make of it. The right sentence depends on what the widget is, which is why writing it is worth the line.

![A view with nothing to list, showing a written explanation and a button to the klyft that fills it](../images/empty-state-light.png){ .light-only }
![A view with nothing to list, showing a written explanation and a button to the klyft that fills it](../images/empty-state-dark.png){ .dark-only }

An empty page is also the one most in need of a way forward, and klyft supplies none on its own. The sentence above is a `text` widget and the action beside it is a `button` widget pointing at a klyft. Both carry `visible = "{{ len(deployments) == 0 }}"`, so they are the empty state rather than a permanent header: once the project has something in it, the page is the table and nothing else.

## Table columns

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `label` | plain string | The column heading, or a button column's text. An expression in it is refused at load. |
| `value` | expression | Evaluated per row, with `row` and `index` in scope. |
| `type` | string | `badge` renders the cell as a status pill, `button` as a per-row button. Omitted, the cell is text. |
| `tone` | expression | For a badge cell: `good`, `warn`, `bad` or `neutral`. Reads the row. |
| `mono` | boolean | Set the column in tabular monospace. |
| `visible` | expression | Show the column only when true. |
| `disabled` | expression | For a button column, draw it inert. Reads the row. |

A column also takes every [action field](#buttons), which is how a table gets a per-row button.

!!! note "`tone` is declared, never guessed"
    klyft holds no list of words it treats as healthy. Such a list is one API's vocabulary compiled into the binary, and it would draw `running` green while leaving `live` grey for no reason a reader could find. Your config knows what your statuses mean; klyft only knows how to draw four tones.

!!! note "`mono` is declared, never guessed"
    klyft cannot tell an identifier from a word by looking at it, and a heuristic that sets one column monospace and the next proportional looks like a bug even when both are identifiers. Set it for ids, commit hashes and keys: things people compare character by character.

## Buttons

A button widget, or a button column, is an **action**. It fires exactly one request or opens exactly one klyft. Anything needing several steps is a klyft, which is what stops views turning into a second orchestration engine.

| Field | Type | Meaning |
| --------- | ---------- | ------- |
| `request` | request id | Fire this request. |
| `klyft` | klyft id | Open this klyft. |
| `input` | table | For a `request`, wires its declared inputs. For a `klyft`, prefills the first step's controls by element name. Sent as the query string either way. |
| `confirm` | value | The question asked before it fires. |
| `style` | string | How it looks. See below. |
| `icon` | string | A Lucide name drawn before the label. |

!!! warning "A button's values arrive as text"
    The wiring is rendered into the query string when the row draws, so by the time a click arrives there is nothing left to evaluate. The types are gone with it: `{{ row.replicas }}` reaches the request as `"3"`, not `3`, and a body field built from it is a JSON string. Wire the same request from a `[[submit]]` and it keeps its type.

    A wiring that renders to nothing is left out rather than sent empty, so the target's own `default` still applies.

    A column's `input` keys are checked like anywhere else: against the request's declared inputs, or against the first step's control names when the button opens a klyft. Only the expressions on the right of them are exempt, since they read a row klyft has not fetched.

```toml
[[widget.column]]
type = "button"                                      # (1)!
label = "Roll back"                                  # (2)!
icon = "rotate-cw"
style = "destructive"
confirm = "Roll {{ row.service }} back? The running version is replaced."
request = "rollback"

[widget.column.input]
deployment = "{{ row.id }}"
service = "{{ row.service }}"
```

1. Required. Only a button acts, so a column or widget naming a `request` or a `klyft` without it is refused at load rather than quietly drawn as text.
2. A button column's `label` is the button's text, not a heading, so the column's own header is left blank. `value` is not read.

### Styles

The names are shadcn's, so a design put together against their docs uses the same words here: `default`, `secondary`, `destructive`, `outline`, `ghost`, `link`.

!!! note "A style says how a button is drawn, and nothing else"
    `destructive` draws the button red. It is not a claim about what the request does, and klyft does not read it as one. A `DELETE` that clears a finished task is routine and may be red; a `POST` that tears down an environment is not, and may not be.

    If an action should ask before it fires, give it a `confirm`. That is the only thing that makes klyft ask, and the question is yours.

!!! note "Icons are declared, never inferred"
    klyft draws the icon you name and no other. Picking one from what a button looks like, a rotate for a request or a trash for a red one, only makes sense against one particular API. No icon means no icon.

## Every block runs, on every draw

A view's `[[request]]` blocks run when the view draws, and again on every `refresh` tick, whatever method they use.

klyft does not treat the method as a claim about what a request does. A `GET` deletes things in plenty of APIs, so it is not evidence of anything, and skipping a block on the strength of it would mean a line in your config quietly never ran.

!!! warning "A view is a page load, and every block runs on each one"
    Opening a view runs its whole chain, and so does every `refresh` tick. A link somebody sends you, a restored tab and a typed address all draw it.

    Another site's page mostly cannot. An `<img>`, a `<script>`, a stylesheet, an iframe and a speculative prefetch are refused before any block runs, and so is a request whose `Origin` is not this instance. A person following a link is allowed, because they see the page it draws.

    That refusal is klyft's, not the cookie's. On an instance whose credentials are `input = true` a stranger stops at the unlock screen anyway; on one using `env` credentials there is nothing to unlock, which is the case the check exists for.

!!! danger "The refusal needs TLS, or loopback"
    klyft decides from the `Sec-Fetch-*` headers, and a browser sends those only to an origin it considers potentially trustworthy: any `https` address, and plain `http` on `localhost` or `127.0.0.1`. Plain `http` at a LAN address is not one, and an `<img>` carries no `Origin` either, so klyft is handed nothing and cannot tell that request from a command line.

    So on `bind = "0.0.0.0"` over plain HTTP the paragraph above does not hold: a page anyone on the network visits can draw a view, with the credentials this instance holds. Put TLS in front and the headers come back, and with them the refusal.

    Still put anything you would not want fired by a page load behind a button, or in a klyft's `[[submit]]`. A view's blocks run whenever the view is opened, by you as much as by anyone.

## See also

- [The evaluation model](../concepts/model.md), for why widget order decides what each can read.
- [klyft files](./klyft.md), for what a button with `klyft` opens.
- [Request files](./request.md), for what a button with `request` fires.
