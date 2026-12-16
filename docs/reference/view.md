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

A manual refresh is always available. Automatic refresh pauses while the tab is hidden. Both retain filters, sorting and the current page where possible.

## Filters and sections

A view interleaves `[[element]]`, `[[compute]]`, `[[request]]`, `[[section]]` and `[[widget]]`. A filter follows the [form element rules](./form.md#element). Set `url = true` to synchronize it with a query parameter of the same name. Changing a filter returns tables to page one. While the view updates, buttons that depend on the edited filter pause immediately. Once the new data appears, press the button to run the action. Clicks during the update are never queued.

If the request that supplies a filter's options fails, the filter keeps its selected keys for the next refresh. A synchronized filter also keeps them in the URL, even when the same outage temporarily hides the control. Downstream expressions receive no unverified selection. If a successful refresh removes or disables a selected option, the filter clears that choice and asks you to choose again.

If a filter’s automatic default depends on a failed read, the URL omits the fallback so reopening the page can recover the default. When only the suggestion fails, you can still pick a verified option to enable the actions that need it. An explicit edit or clear still appears in the URL.

Buttons that depend on a failed read are disabled until the data loads again. For example, if a button passes the selected project to a request, a failed project lookup cannot silently switch the request to its default project. Independent buttons still work. A failed `option_label` lookup also pauses buttons that depend on that selection. The filter keeps the key and shows the restored name when the lookup succeeds.

If a button input such as `{{ row.ids[0] }}` fails to evaluate, that button cannot start a request or open a klyft. Other rows remain usable. A successful expression that returns `""` or `nil` omits the input, so the destination can use its own default.

!!! warning "Keep secrets out of URLs and run history"
    Verification rejects secret fields and values derived from them in synchronized filters, links, button query parameters and action metadata.

```toml
[[element]]
name = "search"
type = "text"
label = "Filter by service"
url = true
span = 6

[[compute]]
filtered = "{{ filter(deployments ?? [], .service contains search) }}"

[[section]]
title = "Deployments"
description = "Services matching your search"
```

A section starts a new row and keeps the same scope. Its description is optional.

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

Omit `span` to give a widget the whole row. Below 48 rem of available dashboard width, widgets normally stack. Adjacent `stat` widgets with `span = 4` stay together as compact counters. From 28 rem, neighboring `badge`, `text` and `stat` summaries with `span = 4` can share a row.

`max_height` caps any widget as a CSS length. A table scrolls inside the cap; anything else is clipped by it. Omit it and the widget is as tall as its content and the page scrolls, which hides nothing.

## Widgets

Native TOML values work directly, including `max = 100` and `source = [3, 8, 5]`. Set `unit` on a numeric widget to label displayed values, scales and tooltips. The underlying data stays numeric. A `stat`, `text`, `badge`, `progress`, `bar` or `sparkline` can set `tone` to `neutral`, `good`, `warn` or `bad`.

A `link` uses `value` for its text and `href` for its destination. A path on the same site opens in this tab unless you set `new_tab = true`. External HTTP and HTTPS links open in a new tab after [confirmation](../concepts/expressions.md#inline-formatting). Link widgets, link columns and inline links use the same blue underline.

```toml
[[widget]]
type = "link"
value = "Open deployment"
href = "{{ deployment.url }}"
new_tab = true
```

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

      klyft checks a literal tone at load time, so `tone = "{{ 'goood' }}"` fails verification. A tone computed from a row depends on the data that arrives at runtime.

    - **`table`**

      A list, one row per item, with declared columns. The only widget with children.

      ```toml
      [[widget]]
      type = "table"
      source = "{{ deployments }}"
      max_height = "24rem"
      empty = "Nothing deployed here."
      row_name = "{{ row.service }} in {{ row.project }}/{{ row.environment }}"
      ```

      Inside a column's expressions, `row` is the current item and `index` is its position.

      Use `row_name` to distinguish targets that share a name. Table buttons include it in their accessible labels, and action menus show it in their heading. When the table scrolls horizontally, the name also appears above inline actions so you can check the target without scrolling back. If you omit it, buttons use their own labels alone. If a configured name fails to load or evaluate, the affected row buttons pause until the name is available. Changing a filter that supplies the name also pauses those buttons until the row refreshes.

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
      row_name = "{{ row.service }}"
      value = "{{ row.memory_mb }}"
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

      `min` and `max` are both optional here, and both mean the same thing they mean elsewhere: the ends of the scale. Omit them to scale the line to the range of its data. The latest reading appears above the chart. The minimum and maximum of the scale appear below it.

      Declare them when you know the frame. Two projects on their own ranges look equally busy, because each fills its own box; framed to the same `min` and `max`, they compare. A reading outside a declared frame sits on the edge, the same as a value past a track's `max`, and the number beside it is still the real one.

      Deriving the range is a convenience klyft offers, not a decision it imposes. That distinction is the whole reason these are accepted rather than refused: 200 lines away, klyft refuses to take a bar's scale from "the largest value present" because that would be klyft deciding what a value is out of. A widget that chose its own range and then would not be told otherwise was the same mistake with the sign flipped.

      Pointing at the line shows the reading under the pointer, and `row_name` says what that reading *is*: a series is a list of numbers, and klyft cannot know that index 3 means three hours ago. Unset, the tooltip shows the number alone. The hover needs no JavaScript, and every point is reachable by keyboard.

    - **`button`**

      Fires one request or opens one klyft. See [Buttons](#buttons).

Widgets accept a plain `label` and an optional `visible` expression. Use `empty` for a message when there is no data, and `disabled` to keep a button visible but inert. Verification rejects `disabled` on links and other non-button widgets.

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

Set `page_size` on a table to paginate rows already fetched. Omit it to show all rows. A column with `sortable = true` sorts by its value. Use `sort_by` to enable sorting by a different per-row expression. Sorting applies to the full filtered list before paging. Neither feature adds parameters to API calls. On narrow screens, scroll the table horizontally to see more columns. The first column stays visible when there is enough room beside it for each other column. A refresh preserves the horizontal position.

!!! tip "Keep columns and actions in order"
    Use `[[widget.column]]` and `[[widget.column.action]]` for every entry. Verification rejects `column = [...]` and `action = [...]` because these inline arrays lose the boundaries between ordered metadata blocks.

| Column property | Meaning |
| --- | --- |
| `type` | `text` by default, or `badge`, `progress`, `link`, `button` or `actions`. |
| `label` | Heading, or the button text. |
| `value` | Cell value. Use `row` for the current item, `row.name` for a field and `index` for its original position. |
| `align` | `left` by default, `center` or `right`. |
| `mono` | Monospace text. |
| `visible` | Evaluated once for the whole column in view scope. |
| `disabled` | Keeps a row button visible and inert. |
| `tone` | Per-row text, badge or progress colour. Text is the default column type. |
| `max`, `unit` | Progress scale and optional unit. |
| `href`, `new_tab` | Link destination and optional new tab. |

```toml
[[widget]]
type = "table"
source = "{{ filtered }}"
page_size = 20

  [[widget.column]]
  label = "Service"
  value = "{{ row.service }}"
  sortable = true

  [[widget.column]]
  label = "Actions"
  type = "actions"
  display = "menu"
  align = "right"

    [[widget.column.action]]
    label = "Clone"
    klyft = "./clone"
    input = { initial_name = "{{ row.service }}" }

    [[widget.column.action]]
    label = "Retry"
    disabled = "{{ row.status != 'failed' }}"
    [widget.column.action.send]
    method = "POST"
    path = "/deployments/{{ row.id }}/retry"
```

The `actions` column draws each `[[widget.column.action]]` in order. Choose `buttons` for labels and optional icons, `icons` for icons with accessible labels and tooltips, or `menu` for a dropdown beside the row’s ellipsis button. The dropdown names the configured `row_name`. Use the arrow keys to move between actions. Escape or a click outside dismisses the menu. Choosing an action closes the menu and opens a separate dialog if the action has a confirmation. Each action follows the button rules below. Set `disabled` on individual actions. A group-level `disabled` fails verification.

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
| `input` | table | Wires declared request or klyft inputs. Sent as the query string either way. |
| `confirm` | value | The question asked before it fires. |
| `style` | string | How it looks. See below. |
| `icon` | string | A Lucide name drawn before the label. |

Use `pass` to forward names unchanged. An inline button nests `send` and optional `response` and `poll` tables under its owning block. It reads the surrounding scope at that point, including `row` inside a table. It runs only on activation.

An inline action carries the data it needs from the displayed view. Using `row.id` captures just that field. Using `row` or a dynamic lookup such as `row[field]` can require the entire row. If the encoded form would exceed 1 MiB, klyft disables the action and explains why. Refer to specific fields to keep the form small.

!!! warning "A button’s wired inputs arrive as text"
    The wiring is rendered into the query string when the row draws, so by the time a click arrives there is nothing left to evaluate. The types are gone with it: `{{ row.replicas }}` reaches the request as `"3"`, not `3`, and a body field built from it is a JSON string. Wire the same request from a `[[submit]]` and it keeps its type.

    Buttons omit empty values so the target can use its own default. Verification rejects a literal empty string or `{{ nil }}` for a required input with no default or environment source. It leaves computed values to runtime.

    A column's `input` keys are checked like anywhere else: against the request's declared inputs, or against the klyft’s declared inputs when the button opens a klyft. Only the expressions on the right of them are exempt, since they read a row klyft has not fetched.

```toml
[[widget.column]]
type = "button"                                      # (1)!
label = "Roll back"                                  # (2)!
icon = "rotate-cw"
style = "destructive"
confirm = "Roll back **{{ row.service }}** to the version before `{{ row.version }}`?"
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

    It needs TLS, or loopback. klyft decides from the `Sec-Fetch-*` headers, and a browser sends those only to an origin it considers potentially trustworthy: any `https` address, and plain `http` on `localhost` or `127.0.0.1`. A LAN address over plain `http` is not one, and an `<img>` carries no `Origin` either, so klyft is handed nothing and cannot tell that request from a command line. Put TLS in front, which is a job for whoever runs the box, and both come back.

    Still put anything you would not want fired by a page load behind a button, or in a klyft's `[[submit]]`. A view's blocks run whenever the view is opened, by you as much as by anyone.

## See also

- [The evaluation model](../concepts/model.md), for why widget order decides what each can read.
- [klyft files](./klyft.md), for what a button with `klyft` opens.
- [Request files](./request.md), for what a button with `request` fires.
