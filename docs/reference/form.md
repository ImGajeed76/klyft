---
title: Form files
description: The nine controls a form can hold, how requests interleave with them so a dropdown can depend on the field above it, and the validation rules that become real HTML constraints.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/form
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 11m

  status: stable

  aliases: [form, forms, element, elements, controls, validate, validation, select, multiselect]

  prev: ./request.md
  next: ./klyft.md
---

# Form files

!!! info "In one line"
    An ordered sequence of controls and requests, where every block can read what the blocks above it produced.

A form lives in `forms/<id>.toml`. It collects values and hands named ones back to the klyft that used it. It is used by a [klyft](./klyft.md), and the writing belongs in that klyft's submit.

```toml title="forms/pick-environment.toml"
[input]
project = { required = true }

[[request]]
use = "list-environments"

[request.input]
project = "{{ project }}"

[[element]]
name = "environment"
type = "select"
label = "Environment"
options = "{{ environments }}"
option_key = "{{ option.id }}"
option_label = "{{ option.name }}"

[output]
environment = "{{ environment?.id }}"
```

The form evaluates its outputs while you edit it. The optional lookup `environment?.id` returns `nil` until you select an environment.

## Order matters

`[[element]]`, `[[compute]]` and `[[request]]` blocks interleave, and each affects only what comes after it. That is what lets a dropdown be filled by a call that depends on a field above it, while ruling out the reverse. See [the evaluation model](../concepts/model.md).

## `[input]` and `[output]`

A step wires the form’s declared inputs. Defaults may read earlier inputs in declaration order. At the end of the form, `[output]` maps local values back to the caller. Put `export = ["service", "version"]` before the first table to export those names unchanged. Each name can be exported only once.

## `[[element]]`

Common fields, whatever the type:

| Field | Type | Meaning |
| ------------- | ---------- | ------- |
| `name` | string | The variable this element writes into state. Labels have none. |
| `type` | string | One of the nine below. |
| `label` | plain text | The control's label. |
| `help` | value | The line under the control. May read state. |
| `placeholder` | plain text | A format example. Not a substitute for a label. |
| `default` | value | The initial value. |
| `visible` | expression | Draw it only when this is true. |
| `disabled` | expression | Draw it inert when this is true. |
| `validate` | list of rules | See [Validation](#validate). |

!!! warning "`label` and `placeholder` are plain text, `help` is not"
    `help` may contain expressions, because an explanation is often about what has been chosen so far and `Must be unique in {{ environment }}` is worth more than a sentence that cannot name the environment.

    A label that changed as you typed would move the ground under a reader, and a placeholder is a format example rather than a reading of anything. Both stay literal on purpose, and one containing `{{` is refused at load rather than printed with its braces showing.

### The nine types

!!! accordion
    - **`text`**

      A single-line text field.

      ```toml
      [[element]]
      name = "subdomain"
      type = "text"
      label = "Preview subdomain"
      placeholder = "pr-482"
      ```

    - **`textarea`**

      A multi-line text field. Same fields as `text`.

    - **`number`**

      A numeric field. `min`, `max` and `step` on the element become real HTML attributes, so the browser participates.

      ```toml
      [[element]]
      name = "cores"
      type = "number"
      label = "Cores"
      default = 2

      min = 1
      max = "{{ node_max_cores }}"
      [element.messages]
      max = "Choose at most {{ node_max_cores }} cores."
      ```

    - **`select`**

      One choice from a list. See [Options](#options).

    - **`multiselect`**

      Several choices from a list. Its value is a list, not a string.

    - **`toggle`**

      A single on/off switch. Its value is a boolean.

      ```toml
      [[element]]
      name = "start_after"
      type = "toggle"
      label = "Start after creating"
      default = true
      ```

    - **`radio`**

      One choice from a small set, all visible at once. Same options fields as `select`. Prefer it when there are two or three choices and seeing them all matters.

    - **`secret`**

      A text field whose value is masked and never shown back on the review step.

    - **`label`**

      Displays text and collects nothing. It has no `name`; its content is `text`.

      ```toml
      [[element]]
      type = "label"
      text = "Rolling {{ service }} back replaces the version currently running."
      ```

### Options

Use a TOML array or an expression that returns a list. A scalar is its own key and default label. Objects need an `option_key` expression that returns a stable, unique, nonempty scalar. The label defaults to the key. Per-option expressions see both `option` and the earlier values in scope.

```toml
[[element]]
type = "radio"
name = "size"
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
default = "{{ size?.memory }}"
```

The browser sends a key. The server looks it up among the current enabled choices. The field holds the **whole item**, so use `size.id` to send the ID. A multiselect holds a list of items.

!!! warning "When a choice disappears"
    A default can wait for its options to load. Once selected, a missing or disabled key clears that choice. The user has to choose again, even if a default exists. Other valid multiselect choices remain selected. If the key still exists, the field gets the updated item.

    If the request fails or the list has duplicate or empty keys, klyft saves the selection for a retry. The same applies when a failed read shows or hides an earlier step that supplies the choices. Later expressions receive no unverified answer. Submission waits until the list can be checked again.

    If the list loads but an `option_disabled` rule cannot be checked, klyft keeps only keys that still exist for retry. An empty list clears every selection. If only the labels fail to load, the field keeps the verified keys and shows an error. With `review = false`, you see the restored label before Run can submit that selection.

### Defaults and visibility

A default follows changes to its dependencies until the first manual edit, including clearing the field. A hidden field contributes no value or validation. Its previous answer returns when it becomes visible again. A disabled field stays visible, keeps its value for submission and skips validation.

If only the default fails, you can still choose from the verified options in an editable select, radio group or multiselect. The field starts empty. Choose an option to continue, or wait for the default to recover. Run shows a recovered suggestion before using it.

A field’s help text stays visible when validation fails. An error takes up space only while it is displayed. Both support [inline formatting](../concepts/expressions.md#inline-formatting).

## `validate`

Put `required`, `min`, `max`, `step`, `minlength`, `maxlength` and `pattern` on the element itself. Each has a default message. Override individual messages by name. The server checks standard constraints first, then custom rules in order, and displays the first failure.

```toml
[[element]]
type = "text"
name = "service"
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

!!! warning "A `pattern` built from an expression is not checked at load"
    klyft compiles a literal one and refuses it if it will not read. A `pattern` assembled from an expression can only be compiled once it has rendered, and one that will not read at that point matches everything rather than nothing, so the rule quietly stops applying. klyft logs it when that happens. A fixed pattern plus a `check` for the part that varies avoids the question.

!!! note "A `check` waits until there is something to check"
    An empty control is one nobody has reached yet, and complaining before they get there is noise, so a `check` is skipped while the value is empty. Use `required` for "must have a value".

    A `toggle` and a `multiselect` are the exception: off and nothing-chosen are answers rather than absences, so a check on either runs whatever the control posted. `check = "{{ accepted }}"` on a toggle is how you insist on a yes.

!!! tip "klyft ships no value vocabulary"
    There is no `format = "hostname"` or `format = "email"`. Validation is a native HTML constraint or an expr `check`, with nothing in between, because a klyft-defined idea of what a hostname is would be an opinion about somebody's API. `pattern` is available when you genuinely need one.

## `[[request]]`

Call a file with `use`, `pass` and an optional `[request.input]` mapping. For a local request, nest `[request.send]`, `[request.response]`, `[request.poll]` and `[request.output]` as needed. Only `send` is required. An inline call has no input declaration. Set `disabled` explicitly to wait for an answer.

```toml
[[request]]
disabled = "{{ project == nil }}"
  [request.send]
  path = "/projects/{{ project.id }}/environments"
  [request.output]
  environments = "{{ response.data }}"
```

## See also

- [klyft files](./klyft.md), which is what uses a form.
- [The evaluation model](../concepts/model.md), for why block order is the semantics.
- [Wiring and scope](../concepts/wiring.md), for what a form does and does not receive.
