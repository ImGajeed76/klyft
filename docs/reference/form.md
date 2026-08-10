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
option_value = "id"
option_label = "name"

[output]
environment = "{{ environment }}"
```

## Order matters

`[[element]]` and `[[request]]` blocks interleave, and each affects only what comes after it. That is what lets a dropdown be filled by a call that depends on a field above it, while ruling out the reverse. See [the evaluation model](../concepts/model.md).

## `[input]` and `[output]`

Identical in shape to a request's, including the one-pass resolution: name order, each entry seeing only the siblings settled before it, whether or not the step wired them. `[input]` declares what the form needs from its step, and it receives only what the step wired. `[output]` names what goes back to the klyft; everything else stays local, so a scratch field used to filter a list never leaks upward.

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

      A numeric field. `min`, `max` and `step` in a validate rule become real HTML attributes, so the browser participates.

      ```toml
      [[element]]
      name = "cores"
      type = "number"
      label = "Cores"
      default = 2

      [[element.validate]]
      min = 1
      max = "{{ node_max_cores }}"
      message = "Between 1 and {{ max_replicas }} in this environment."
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

`select`, `multiselect` and `radio` take an `options` expression. It yields either a list of scalars, where each is both the stored value and the visible label, or a list of objects.

=== "A list of scalars"
    ```toml
    [[element]]
    name = "service"
    type = "select"
    options = "{{ ['web', 'api', 'worker'] }}"
    ```

    Each item is used as both value and label.

=== "A list of objects"
    ```toml
    [[element]]
    name = "environment"
    type = "select"
    options = "{{ environments }}"
    option_value = "id"
    option_label = "name"
    ```

    `option_value` and `option_label` name the fields to read from each object. `option_value` alone shows the value as its own label, which is the ordinary way to offer a list of ids.

!!! note "Why name the fields rather than reshape the list"
    The expression language cannot build an object literal inside a predicate, so `map(xs, {id: .a, label: .b})` is not expressible. Naming the fields is also better than projecting: the renderer learns the shape declaratively instead of trusting a transformation.

!!! danger "An empty options list renders an empty control"
    klyft does not hide a select whose options resolved to nothing, and does not substitute a message. If that should not be shown, say so: `visible = "{{ len(environments) > 0 }}"`. A rule a reader cannot find in the file is a rule they cannot reason about.

!!! note "What load refuses in a form"
    Each of these is an error rather than a surprise in the browser:

    - an element with no `type`, or one klyft does not have
    - an element that collects a value with no `name` at all
    - two elements sharing a `name`
    - a `select`, `multiselect` or `radio` with no `options`
    - setting `option_label` without `option_value`, which would drop every option
    - a `validate` rule that sets nothing
    - constraints on any `validate` rule but the first
    - an `[input]` entry setting both `env` and `value`
    - an `[input]` `default` or `value` that will not compile, or that reads a name not in scope where it is resolved
    - an expression in a `label` or a `placeholder`
    - a literal `pattern` that will not compile

## `validate`

A list of rules, so each carries its own message and "too small" and "too big" can say different things.

| Field | Becomes | Meaning |
| ----------- | ------------------- | ------- |
| `required` | HTML attribute | Must have a value. |
| `min` | HTML attribute | Lower bound for a number. |
| `max` | HTML attribute | Upper bound for a number. |
| `step` | HTML attribute | Numeric granularity. |
| `minlength` | HTML attribute | Shortest allowed text. |
| `maxlength` | HTML attribute | Longest allowed text. |
| `pattern` | HTML attribute | A regular expression the value must match. |
| `check` | server-side only | An expression that must evaluate true. |
| `message` | the error shown | What the reader is told when this rule fails. |

```toml
[[element.validate]]
required = true
minlength = 3
message = "At least three characters."

[[element.validate]]
check = "{{ subdomain not in taken }}"
message = "{{ subdomain }} is already serving a preview."
```

!!! warning "Only the first rule may carry constraints"
    An element cannot have two different `max` attributes, so a constraint on a later rule is refused at load rather than quietly ignored. Put your bounds in the first rule and use `check` for everything a bound cannot express, such as two fields that have to agree.

The HTML attributes are there so the browser can participate and the reader gets an answer without a round trip, not because they are the check: the server evaluates the rules too.

!!! warning "A `pattern` built from an expression is not checked at load"
    klyft compiles a literal one and refuses it if it will not read. A `pattern` assembled from an expression can only be compiled once it has rendered, and one that will not read at that point matches everything rather than nothing, so the rule quietly stops applying. klyft logs it when that happens. A fixed pattern plus a `check` for the part that varies avoids the question.

!!! note "A `check` waits until there is something to check"
    An empty control is one nobody has reached yet, and complaining before they get there is noise, so a `check` is skipped while the value is empty. Use `required` for "must have a value".

    A `toggle` and a `multiselect` are the exception: off and nothing-chosen are answers rather than absences, so a check on either runs whatever the control posted. `check = "{{ accepted }}"` on a toggle is how you insist on a yes.

!!! tip "klyft ships no value vocabulary"
    There is no `format = "hostname"` or `format = "email"`. Validation is a native HTML constraint or an expr `check`, with nothing in between, because a klyft-defined idea of what a hostname is would be an opinion about somebody's API. `pattern` is available when you genuinely need one.

## `[[request]]`

A call site, identical to one in a view or a klyft.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `use` | request id | Which request to call. |
| `input` | table | Wires the request's declared inputs from this form's scope. |
| `disabled` | expression | Skip this call when true. |

!!! danger "Put only reads here"
    A form is drawn again as someone types, so a request in it fires on every keystroke. Writes belong in the klyft's `[[submit]]`, which runs once.

    klyft does not check this and cannot: the method is no guide to what a request does, and a `GET` deletes things in plenty of APIs. A block written here is one you told klyft to run whenever the form draws.

```toml
[[request]]
use = "list-environments"
disabled = "{{ project == '' }}"

[request.input]
project = "{{ project }}"
```

## See also

- [klyft files](./klyft.md), which is what uses a form.
- [The evaluation model](../concepts/model.md), for why block order is the semantics.
- [Wiring and scope](../concepts/wiring.md), for what a form does and does not receive.
