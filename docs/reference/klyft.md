---
title: klyft files
description: "A task that changes something: steps that collect, a generated review, then a submit that is the only place a klyft writes anything."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/klyft
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 8m

  status: stable

  aliases: [klyft file, klyfts, step, steps, submit, review, wizard, multi-step]

  prev: ./form.md
  next: ./view.md
---

# klyft files

!!! info "In one line"
    Steps collect values, a generated review shows them back, and submit is the only place anything is written.

A klyft lives in `klyfts/<id>.toml`. It is the unit that changes something. Everything before submit is collection, and that separation is the whole safety model: there is exactly one path that mutates anything, and one place that records what it did.

```toml title="klyfts/reboot-guest.toml"
title = "Reboot a guest"
icon = "power"

[[request]]
use = "list-nodes"

[[step]]
title = "Pick a node"
form = "pick-node"

[step.input]
nodes = "{{ nodes }}"

[[step]]
title = "Pick a guest"
form = "pick-guest"

[step.input]
node = "{{ node }}"

[[submit]]
use = "reboot-guest"

[submit.input]
node = "{{ node }}"
vmid = "{{ guest }}"
```

## Top-level fields

| Field | Type | Default | Meaning |
| -------- | ------- | ------- | ------- |
| `title` | string | the id | Shown as the page heading and in the sidebar. |
| `icon` | string | none | A [Lucide](https://lucide.dev/icons) name. |
| `review` | boolean | `true` | Whether the generated review section is shown before submit. |

## `[[step]]`

One page of the klyft: a form, wired to the klyft's state.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `title` | string | The step's name in the progress indicator. |
| `form` | form id | The form this step renders. |
| `input` | table | Wires the form's declared inputs from the klyft's scope. |
| `disabled` | expression | Skip this step when true. |

!!! danger "A step passes nothing it does not name"
    A form does not receive what an earlier step collected, even when the names match exactly. klyft refuses to load a step that leaves an input unwired unless that input supplies its own value through `default`, `value` or `env`.

    That is what makes a form portable: its `[input]` block is the complete list of what it needs. See [Wiring and scope](../concepts/wiring.md#nothing-is-inherited).

A step contributes to state whatever its form declared in `[output]`.

## `[[request]]`

Requests may be interleaved with steps to fetch data the steps need, and they follow the same top-to-bottom rule as everywhere else: a request placed above a step can feed it, and one placed below cannot. A block below the step on screen does not run until the reader reaches the step it feeds.

!!! danger "Only reads go here"
    A step is drawn again as someone types, so a write between steps would fire on every keystroke. klyft refuses one at load rather than skipping it quietly and leaving whatever it declared unset. Writes belong in `[[submit]]`.

```toml
[[request]]
use = "list-nodes"       # runs before the step below

[[step]]
form = "pick-node"

[step.input]
nodes = "{{ nodes }}"
```

## `[[submit]]`

The write. Submit entries are **not** part of the block order: they always run after every step, in the order they are written.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `use` | request id | Which request to fire. |
| `input` | table | Wires that request's inputs from everything the klyft collected. |
| `disabled` | expression | Skip this call when true. |

Several submit entries make a chain. Each one's outputs join the scope for the ones after it, so a create can hand an id to a start:

```toml
[[submit]]
use = "clone-guest"

[submit.input]
source = "{{ template }}"
name = "{{ hostname }}"

[[submit]]
use = "start-guest"

[submit.input]
vmid = "{{ new_vmid }}"   # an output of clone-guest
```

!!! warning "A failing step stops the chain"
    If a submit request does not succeed, the ones after it do not run, and the run panel shows them dropped rather than pending. klyft does not roll anything back, because it has no idea what undoing your API's operations would mean. Order submits so the least reversible one is last.

## The review step

Before submit, klyft generates a review section listing everything the steps collected. You do not write it, and a klyft never needs a hand-built summary form.

- A `secret` element's value is never shown back.
- A `multiselect` shows all of its values.
- Set `review = false` to suppress the section entirely.

## While it runs

Submitting replaces the form with a progress screen. There is nothing left to fill in and nothing useful to go back to, so the screen shows only what is happening: each planned request, its outcome as it arrives, and how long it took.

The whole plan is visible from the first moment rather than growing as requests finish, because a three-request flow that renders one row at a time looks like a one-request flow that keeps surprising you.

!!! note "Closing the tab"
    klyft has no database and no session: the browser holds the in-progress state and posts it back at each step. Closing the tab therefore loses a half-finished klyft. A submitted run is different, and can be followed by its id after a reload.

## See also

- [Form files](./form.md), for what a step renders.
- [Runs and the run panel](../concepts/runs.md), for what happens after submit.
- [The evaluation model](../concepts/model.md#submit-is-deliberately-outside-the-order), for why submit sits outside the block order.
