---
title: Form files
description: Look up form controls, how they validate answers and which values a step can share with a workflow.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/form
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 10m

  status: stable

  aliases: [form, forms, element, elements, controls, validate, validation, select, multiselect]
  prev: ./view.md
  next: ./klyft.md
---

# Form files

A form in `forms/<id>.toml` collects answers for a [workflow step](./klyft.md). It reads its inputs, runs blocks [in file order](../concepts/model.md) and returns the values it exports.

## Top-level keys, `[input]`, and `[output]`

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `export` | list of strings | empty | Exports local names unchanged. Must precede the first table, with no duplicates or `[output]` collisions. |
| `[constants]` | table | empty | Static values in local scope. `{{` expressions and `global` shadowing fail verification. |
| `[input]` | table of declarations | empty | Calling-step values. Accepts `required` (boolean, default `false`), `default` (may read earlier inputs), and `env` (environment variable). |
| `[output]` | table of expressions | empty | Maps exported names from final scope. Cannot declare `global`. |

Inputs without `default` or `env` must be wired by the caller, even when `required = false`. `[output]` runs on every edit, so use `?.` (`environment?.id`) for possibly empty fields. Unexported names stay local.

## Elements

Declare controls as `[[element]]` tables. Inline arrays (`element = [...]`) fail verification.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `name` | string | required except `label` | Unique scope variable name. |
| `type` | string | required | One of the nine types below. |
| `label` | plain text | none | Control label. `{{` expressions fail verification. |
| `placeholder` | plain text | none | Example shown in an empty control. `{{` expressions fail verification. |
| `help` | value | none | Helper line under the control. Reads scope, supports inline formatting (see [Expressions](../concepts/expressions.md)), and stays visible on error. |
| `text` | value | none | `label` display text. Reads scope, supports inline formatting. |
| `default` | value | none | Initial value. |
| `visible` | expression | `true` | Renders and evaluates only when true. |
| `disabled` | expression | `false` | Prevents edits when true. |
| `messages` | table (`[element.messages]`) | empty | Custom errors by constraint name. |
| `validate` | array (`[[element.validate]]`) | empty | Custom checks run after standard constraints. |

`span` and `url` are view-only ([View files](./view.md)) and rejected here.

### Control types

| Type | Rendered control | Value type in scope | Specific rules |
| --- | --- | --- | --- |
| `text` | Single-line input | string | `required`, `minlength`, `maxlength`, `pattern`. |
| `textarea` | Multi-line input | string | Same fields and constraints as `text`. |
| `number` | Numeric input | number (`nil` when empty or non-numeric) | `min`, `max`, `step`. |
| `select` | Single-choice dropdown | selected item (scalar or object) | Requires `options` ([Choices](#choices)). |
| `multiselect` | Multi-choice list | list of selected items | Requires `options`. Empty selection still runs `validate`. |
| `toggle` | On/off switch | boolean | Off still runs `validate`. |
| `radio` | Visible single-choice group | selected item (scalar or object) | Requires `options`, same fields as `select`. |
| `secret` | Masked text input | string | Masked on generated reviews. Cannot appear in custom reviews, `[meta]`, URL filters, links or error messages. |
| `label` | Display-only text | none | Takes `text`, no `name`. Collects nothing. |

### Defaults, visibility, and disabled state

- `default` tracks dependency changes until the first manual edit or clear.
- Hidden controls (`visible` false) emit no value and skip validation, restoring their answer when shown.
- Disabled controls (`disabled` true) stay visible, submit their value, and skip validation.
- If only `default` fails on an editable `select`, `radio`, or `multiselect`, it starts empty so the user can pick or wait. If the [workflow](./klyft.md) sets `review = false`, recovered defaults appear before Run submits.

## Choices

In Skiff’s [project form](../../examples/skiff/forms/project.toml), `label` names the dropdown and `option_label` names each project. The form exports only the selected ID.

```toml title="forms/project.toml"
[[request]]
use = "./list-projects"

[[element]]
name = "project"
type = "select"
label = "Project"
options = "{{ projects }}"
option_key = "{{ option.id }}"
option_label = "{{ option.name }}"
required = true

[output]
project = "{{ project?.id }}"
```

`select`, `multiselect`, and `radio` require `options`. Option fields on other types fail verification.

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `options` | list or expression | required | Array or expression of scalars or objects. |
| `option_key` | expression | item itself (scalars) | Required for objects. Stable, unique, nonempty scalar. |
| `option_label` | expression | the key | Choice display label. |
| `option_disabled` | expression | `false` | Disables choice when true. |

`option_key`, `option_label`, and `option_disabled` see `option` and prior scope. The browser posts the key, the server verifies it against enabled choices, and scope receives the **whole item** (or list for `multiselect`).

```toml title="forms/size.toml"
[[element]]
type = "radio"
name = "size"
label = "Instance size"
options = [
  { id = "s", name = "Small", memory = 1024, available = true },
  { id = "m", name = "Medium", memory = 2048, available = false },
]
option_key = "{{ option.id }}"
option_label = "{{ option.name }}"
option_disabled = "{{ !option.available }}"
default = "s"

[[element]]
type = "number"
name = "memory"
label = "Memory (MB)"
default = "{{ size?.memory }}"
```

### When choices change

Defaults wait for the options to load. klyft withholds unverified answers from later blocks and blocks submission until the problem clears.

| What happened | What the user sees |
| --- | --- |
| A key disappeared or became disabled | That choice clears, even with a default. Other valid selections keep their keys and get the latest data. |
| The list is empty | All selections clear. |
| The request failed, keys are empty or duplicated, or a failed read hid the supplying step | Selections stay available for retry. |
| `option_disabled` failed | Only keys still present in the list stay available for retry. |
| Only `option_label` failed | Verified keys stay selected. With `review = false`, the user sees the restored label before Run can submit. |
| Only the default failed | If the list has an enabled option, the user can choose it manually. |

## Validation

Standard constraints sit directly on `[[element]]`, accept literals or expressions seeing prior scope and the element's own name, render as HTML attributes, and run server-side.

| Constraint | Type | Default server message | Notes |
| --- | --- | --- | --- |
| `required` | boolean or expression | `<label> is required.` | Rejects empty answers. |
| `min` | number or expression | `Enter a value of at least <min>.` | Lower bound. |
| `max` | number or expression | `Enter a value of at most <max>.` | Upper bound. |
| `step` | number or expression | `Use increments of <step>.` | Grid from `min` (or `0`). Non-numeric `number` reports `Enter a number.` |
| `minlength` | integer or expression | `Enter at least <minlength> characters.` | Unicode runes. |
| `maxlength` | integer or expression | `Enter at most <maxlength> characters.` | Unicode runes. |
| `pattern` | regex string or expression | `Use the requested format.` | Anchored (`^(?:...)$`). |

Override messages in `[element.messages]` using exact declared constraint names. Messages support expressions and inline formatting.

Custom rules use `[[element.validate]]`.

| Field | Type | Meaning |
| --- | --- | --- |
| `check` | expression (required) | Must be true. Sees prior scope and own name. |
| `message` | value (required) | Shown when `check` is false or fails. Supports inline formatting. |

```toml title="forms/service.toml"
[input]
existing_names = { required = true }

[[element]]
type = "text"
name = "service"
label = "Service"
required = true
minlength = 3
maxlength = 64

  [element.messages]
  required = "Choose a service name."
  minlength = "Use at least three characters."

  [[element.validate]]
  check = "{{ service not in existing_names }}"
  message = "This service already exists."
```

- For an empty required field the server reports `required`. For other answers it checks `minlength`, `maxlength`, `min`, `max`, `step`, `pattern`, then `[[element.validate]]` in order, stopping at the first failure.
- Custom `check` skips empty controls except `toggle` (off) and `multiselect` (empty list), so `check = "{{ accepted }}"` enforces a checked toggle. Use `required = true` to reject empty controls.
- No built-in `format` validators (`email`, `hostname`). Combine HTML constraints, `pattern`, and `[[element.validate]]`.

!!! warning "Expression-built patterns compile at runtime"
    Literal `pattern` strings compile at load and reject invalid regex. Expression patterns compile after rendering, logging a warning and matching everything if invalid. Use a literal `pattern` plus `check` for dynamic parts.

## Requests and compute

`[[compute]]` binds local names without HTTP calls.

`[[request]]` fetches lookup data during evaluation via a file (`use`, `pass`, `[request.input]`, optional `disabled`) or inline request (`[request.send]`, optional `response`, `poll`, `output`, `meta`). See [Request files](./request.md). `./` resolves from the form's directory. Inline requests omit `[input]` and read form scope directly.

Requests with an empty required input skip with unset outputs. Set `disabled` when an inline request must wait for an earlier answer.

```toml title="forms/pick-environment.toml"
[input]
project = { required = true }

[[request]]
disabled = "{{ project == nil }}"

  [request.send]
  path = "/projects/{{ project }}/environments"

  [request.output]
  environments = "{{ response.data }}"
```
