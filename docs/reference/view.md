---
title: View files
description: Look up widget types, table columns and the settings that connect dashboard buttons to requests or workflows.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/view
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 10m

  status: stable

  aliases: [view, views, widget, widgets, dashboard, table, stat, badge, span, refresh, progress, bar, sparkline, chart, graph, link]
  prev: ./request.md
  next: ./form.md
---

# View files

A dashboard in `views/<id>.toml` reads data and draws widgets [in file order](../concepts/model.md). Skiff’s [Deployments view](../../examples/skiff/views/deployments.toml) uses one request for its stats and table.

## Top-level fields

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `title` | string | the file ID | Page heading and sidebar label. |
| `icon` | string | none | [Lucide](https://lucide.dev/icons) icon name. Unknown names warn and draw a fallback box. |
| `refresh` | duration | off | Re-runs the view on a timer (minimum `1ms`). |
| `[constants]` | table | empty | Static values in local scope. `{{` expressions and `global` shadowing fail verification. |

Manual refresh is always available, and automatic refresh pauses in hidden tabs. Both keep active filters, sorting, and the current page where possible.

!!! warning "Use read-only requests on page load"
    Opening or refreshing a view runs its enabled `[[request]]` blocks, regardless of HTTP method. Put writes behind a button or in a workflow’s `[[submit]]`.

## Blocks, filters, and sections

Views interleave `[[element]]`, `[[compute]]`, `[[request]]`, `[[section]]`, and `[[widget]]` blocks as arrays of tables (`[[...]]`). Inline arrays like `widget = [...]` fail verification.

- `[[request]]` calls a file (`use`, `pass`, `[request.input]`, `disabled`) or inline request (`[request.send]`, optional `response`, `poll`, `output`, `meta`). `./` resolves from the view's directory. See [Request files](./request.md).
- `[[compute]]` binds local names without network calls.
- `[[section]]` starts a grid row without changing scope, taking plain-text `title` (required) and `description` (optional).
- `[[element]]` adds a filter following [Form files](./form.md) plus two view-only keys.

| Filter field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `span` | integer (`1` to `12`) | `12` | Columns on the 12-column grid. |
| `url` | boolean | `false` | Syncs with a matching URL query parameter. |

Filter changes reset tables to page 1 and pause dependent buttons until updated. Clicks during updates are never queued.

Filter availability.

- Failed option requests keep selected keys for retry. `url = true` keeps them in the query string even while hidden.
- Downstream expressions get no unverified selections. Buttons depending on a failed read or `option_label` stay disabled until recovery, while independent buttons stay active.
- A refresh removing or disabling a selected option clears it and prompts again.
- When an automatic default depends on a failed read, the URL omits the fallback so reloads can recover it. If only the default fails, picking a verified option enables dependent actions. Manual edits and clears still update the URL.

!!! warning "Keep secrets out of URLs and run history"
    Verification rejects `secret` elements and derived values in `url = true` filters, link destinations, inline links, button inputs, and action metadata.

```toml title="views/deployments.toml, filter and section example"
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

## Layout

Blocks flow across a 12-column grid in document order and wrap.

| `span` | Width |
| --- | --- |
| omitted or `0` | Full width (`12` columns). |
| `1` to `12` | Column count (`3` quarter, `4` third, `6` half). |
| below `0` or above `12` | Rejected at load. |

Below `48rem`, widgets stack except for adjacent `span = 4` summaries. From `28rem` to just below `48rem`, these can be `badge`, `text` or `stat`. Below `28rem`, only adjacent `stat` widgets share a row.

## Widgets

Shared `[[widget]]` fields.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `type` | string | required | `stat`, `text`, `badge`, `link`, `table`, `progress`, `bar`, `sparkline`, or `button`. |
| `label` | plain text | none | Heading or button label. `{{` expressions fail verification. |
| `span` | integer (`1` to `12`) | `12` | Grid column span. |
| `max_height` | CSS length | none | Height cap like `"24rem"`. Tables scroll, others clip. Omit to grow. |
| `visible` | expression | `true` | Draws only when true. |
| `empty` | value | varies | Empty fallback (`"Nothing to show."` on tables, a dash on stats). Supports inline formatting. |
| `unit` | string | none | Suffix on values, scales, and tooltips (`stat`, `progress`, `bar`, `sparkline` only). |
| `tone` | expression | `neutral` | `good`, `warn`, `bad`, `neutral`, or empty (`stat`, `text`, `badge`, `progress`, `bar`, `sparkline` only). Invalid literals fail verification. |

Native TOML values work directly (`max = 100`, `source = [3, 8, 5]`). `min` and `max` must be numbers, so `max = "100"` fails verification.

### Per-type options

| Widget type | Required fields | Optional type-specific fields | Notes |
| --- | --- | --- | --- |
| `stat` | none (`value` typical) | `value`, `tone`, `unit`, `empty` | Single prominent metric under its label. |
| `text` | none (`value` typical) | `value`, `tone`, `empty` | Wrapping prose with inline formatting (see [Expressions](../concepts/expressions.md)). |
| `badge` | none (`value` typical) | `value`, `tone`, `empty` | Status pill. Unset or unknown `tone` draws neutral. |
| `link` | `value`, `href` | `new_tab` (default `false`) | Same-site paths open in-tab unless `new_tab = true`. External `http`/`https` links confirm before opening in a new tab. |
| `table` | `source` | `column` (`[[widget.column]]`), `page_size`, `row_name`, `empty` | Iterates `source` with `row` and `index`. |
| `progress` | `value`, `max` | `tone`, `unit`, `empty` | Proportion against `max`. Values above `max` fill the track and still print the actual number. |
| `bar` | `source`, `value`, `max` | `row_name`, `tone`, `unit`, `empty` | One track per item. `value`, `row_name`, `tone` run per item (`row`, `index`). `max` runs in view scope for one scale. |
| `sparkline` | `source`, `value` | `min`, `max`, `row_name`, `tone`, `unit`, `empty` | Line series. `min`, `max`, `tone` run in view scope. Omitted bounds scale to data. |
| `button` | `label`, one destination | `request`, `klyft`, `input`, `pass`, inline `send`, `confirm`, `style`, `icon`, `disabled` | Fires a request or opens a klyft. `disabled` fails on other widget types. |

### Charts and `row_name`

`row_name` works only on `table`, `bar`, and `sparkline`, failing verification elsewhere.

- `table` uses it for accessible button labels, menu headings, and horizontal-scroll action captions. If it fails or depends on a pending filter edit, that row's buttons pause until recovery.
- `bar` labels each track, with the shared scale once in the header.
- `sparkline` labels hovered or focused points, with the latest reading above and scale bounds below. Series over 96 points draw the full line without hover bands and show the point count in the caption.

![Skiff Usage view with badge, stat, text, sparkline, progress bar, per-service bars, table, and Deploy button](../images/view/usage-light.webp){ .light-only }
![Skiff Usage view with badge, stat, text, sparkline, progress bar, per-service bars, table, and Deploy button](../images/view/usage-dark.webp){ .dark-only }

=== "Sparkline"
    ```toml title="views/usage.toml"
    [[widget]]
    type = "sparkline"
    label = "Requests per hour"
    source = "{{ requests }}"
    value = "{{ row.count }}"
    row_name = "{{ row.hours_ago }}h ago"
    empty = "Skiff has no request history for Atlas yet."
    ```

=== "Progress"
    ```toml title="views/usage.toml"
    [[widget]]
    type = "progress"
    span = 4
    label = "Deployment slots"
    value = "{{ deployments_used }}"
    max = "{{ deployment_limit }}"
    tone = "{{ deployments_used >= deployment_limit ? 'bad' : deployments_used * 10 >= deployment_limit * 8 ? 'warn' : 'good' }}"
    empty = "No plan reported."
    ```

=== "Bar"
    ```toml title="views/usage.toml"
    [[widget]]
    type = "bar"
    span = 8
    label = "Memory per service"
    unit = "MB"
    source = "{{ services }}"
    row_name = "{{ row.service }}"
    value = "{{ row.memory_mb }}"
    max = "{{ memory_limit }}"
    tone = "{{ row.memory_mb > memory_limit ? 'bad' : row.memory_mb * 10 >= memory_limit * 8 ? 'warn' : 'good' }}"
    empty = "Nothing deployed, so nothing is using memory."
    ```

## Table columns

Set `page_size` on the table widget to limit rows per page. By default all rows appear. klyft sorts the full filtered list on the server before selecting the page. Narrow tables scroll horizontally and pin the first column when space allows.

Use `[[widget.column]]` for columns and `[[widget.column.action]]` for grouped [buttons](#buttons). Inline arrays (`column = [...]`, `action = [...]`) fail verification.

| Column field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `type` | string | `text` | `text`, `badge`, `progress`, `link`, `button`, or `actions`. |
| `label` | plain text | none | Heading, or button text on `button` columns (header stays blank). |
| `value` | value | none | Per-row content (`row`, `index`). Required on `link` and `progress`. |
| `align` | string | `left` | `left`, `center`, or `right`. |
| `mono` | boolean | `false` | Tabular monospace. |
| `visible` | expression | `true` | Evaluated once per column in view scope. |
| `disabled` | expression | `false` | Per-row (`button` columns and `[[widget.column.action]]` only). Rejected on `actions` columns. |
| `tone` | expression | `neutral` | Per-row colour (`text`, `badge`, `progress` only). |
| `max` | value | none | Per-row scale bound. Required on `progress`, rejected elsewhere. |
| `unit` | string | none | Unit suffix (`progress` only). |
| `href` | expression | none | Per-row URL. Required on `link`, rejected elsewhere. |
| `new_tab` | boolean | `false` | Opens in a new tab (`link` only). |
| `sortable` | boolean | `false` | Sorts by `value` (or `sort_by`). Requires `value` or `sort_by`. |
| `sort_by` | expression | none | Per-row sort key. Enables sorting without `sortable = true`. |
| `display` | string | `buttons` | `buttons`, `icons`, or `menu` (`actions` columns only). |

`actions` columns require at least one `[[widget.column.action]]`, rendered in order.

- `buttons` (default) draws labels and optional icons.
- `icons` draws icon-only buttons with accessible labels and tooltips (each needs `icon`).
- `menu` draws an ellipsis trigger for a popover headed with `row_name`. Arrow keys navigate, Escape or outside clicks close it, and `confirm` actions close it before their dialog.

```toml title="views/deployments.toml, table excerpt"
[[widget]]
type = "table"
source = "{{ filtered }}"
page_size = 10
empty = "Nothing deployed yet."
row_name = "{{ row.project }}/{{ row.environment }}/{{ row.service }} · {{ row.version }}"

  [[widget.column]]
  label = "Service"
  sortable = true
  value = "{{ row.service }}"

  [[widget.column]]
  type = "actions"
  label = "Actions"
  align = "right"

    [[widget.column.action]]
    label = "Redeploy"
    icon = "rotate-cw"
    style = "outline"
    request = "./redeploy"
    input = { deployment = "{{ row.id }}", service = "{{ row.service }}" }

    [[widget.column.action]]
    label = "Roll back"
    icon = "undo-2"
    style = "destructive"
    request = "./rollback"
    confirm = "Roll back **{{ row.service }}** in **{{ row.project }}/{{ row.environment }}** to the version before `{{ row.version }}`?"
    input = { deployment = "{{ row.id }}", service = "{{ row.service }}" }
```

## Buttons

`button` widgets, `button` columns, and `[[widget.column.action]]` share this schema. Each targets one request file, klyft file, or inline request. Action keys on non-buttons fail verification.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `label` | plain text | required | Visible text and accessible name. |
| `request` | request ID | none | Request from `requests/` (supports `./`). |
| `klyft` | klyft ID | none | Workflow from `klyfts/` (supports `./`). |
| `input` | table of expressions | empty | Wires target `request` or `klyft` inputs. |
| `pass` | list of strings | empty | Forwards same-named scope variables to `input`. |
| `confirm` | value | none | Confirmation dialog question. Supports inline formatting. |
| `style` | string | `default` | `default`, `secondary`, `destructive`, `outline`, `ghost`, or `link`. |
| `icon` | string | none | Lucide icon before the label. |
| `disabled` | expression | `false` | Keeps button visible and inert when true. |

`style` is visual only. `destructive` paints the button red without prompting, so set `confirm` to ask first.

### Query-string inputs

`request` and `klyft` buttons encode `input` into the query string at render time.

- Values arrive as text (`{{ row.replicas }}` becomes `"3"`, not `3`). Use a klyft `[[submit]]` for typed JSON bodies.
- `""` or `nil` omits the parameter so the target's default applies. Literal `""` and `{{ nil }}` fail verification for required inputs without default or `env`.
- A failed input disables only that button, leaving other rows active.

### Inline button requests

Instead of `request`, `klyft`, `input`, or `pass`, nest an inline request (`send`, optional `response`, `poll`, `output`, `meta`) under the button.

```toml title="views/deployments.toml, inline action example"
[[widget.column.action]]
label = "Redeploy"

  [widget.column.action.send]
  method = "POST"
  path = "/deployments/{{ row.id }}/redeploy"
```

Inline actions read surrounding scope (including `row` and `index` in tables) and run only on click. klyft seals captured values for the current config generation and posts them back. Specific fields (`row.id`) capture only those fields, while `row` or dynamic keys (`row[field]`) capture the whole row. Sealed payloads over 1 MiB disable the action and report the limit.
