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

```toml title="klyfts/deploy.toml"
title = "Deploy"
icon = "rocket"

[[request]]
use = "list-projects"

[[step]]
title = "Project"
form = "pick-project"

[step.input]
projects = "{{ projects }}"

[[step]]
title = "Target"
form = "pick-environment"

[step.input]
project = "{{ project }}"

[[submit]]
use = "deploy"

[submit.input]
project = "{{ project }}"
environment = "{{ environment }}"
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

### A skipped step keeps its place

`disabled` reads the state as it stands where the step is written, so it can depend on what the steps above it collected. When it is true the step is not drawn, contributes no `[output]`, and cannot hold up the flow: a `required` field on a step nobody reaches never complains. Moving forward past it lands on the next step that is shown, and moving back lands on the previous one, so the step behind it stays reachable.

The progress indicator follows the same answers. Change something that rules a later step out and it disappears from the indicator on the spot, without waiting for the reader to walk into it.

!!! note "The position is fixed, the visibility is not"
    A step keeps the position it was declared in whether or not it shows. Values are stored against the step that collected them, so renumbering the steps after a hidden one would rebind every answer to a different control.

    Working out whether a later step shows never sends a request. A `[[request]]` written below the step on screen still waits until the reader gets there.

## `[[request]]`

Requests may be interleaved with steps to fetch data the steps need, and they follow the same top-to-bottom rule as everywhere else: a request placed above a step can feed it, and one placed below cannot. A block below the step on screen does not run until the reader reaches the step it feeds.

!!! danger "Put only reads here"
    A step is drawn again as someone types, so a request between steps fires on every keystroke. Writes belong in `[[submit]]`, which runs once.

    klyft does not check this and cannot: the method is no guide to what a request does, and a `GET` deletes things in plenty of APIs. A block written here is one you told klyft to run whenever the step draws.

```toml
[[request]]
use = "list-projects"    # runs before the step below

[[step]]
form = "pick-project"

[step.input]
projects = "{{ projects }}"
```

!!! note "These run again at submit"
    Submitting re-walks the klyft rather than trusting what the browser posted back, so every `[[request]]` block runs once more. A next free id is only true at the moment it is asked for, and submitting on one read minutes earlier is how two people are handed the same one. The cost is that these blocks are fetched again on the way to a submit.

## `[[submit]]`

The write. Submit entries are **not** part of the block order: they always run after every step, in the order they are written.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `use` | request id | Which request to fire. |
| `input` | table | Wires that request's inputs from everything the klyft collected. |
| `disabled` | expression | Skip this call when true. |

Several submit entries make a chain. Each one's outputs join the scope for the ones after it, so a later entry can read what an earlier one produced:

```toml
[[submit]]
use = "deploy"

[submit.input]
project = "{{ project }}"
environment = "{{ environment }}"
service = "{{ service }}"
version = "{{ version }}"

[[submit]]
use = "run-migrations"
disabled = "{{ task == '' }}"   # (1)!

[submit.input]
project = "{{ project }}"
environment = "{{ environment }}"
```

1. `task` is an output of `deploy` above, so this reads something that did not exist when the klyft started. Every input a submit wires must be one the request declares; only the names on the right come from the growing scope.

!!! warning "A failing step stops the chain"
    If a submit request does not succeed, the ones after it do not run, and the run panel shows them dropped rather than pending. klyft does not roll anything back, because it has no idea what undoing your API's operations would mean. Order submits so the least reversible one is last.

## The review step

Before submit, klyft generates a review section listing everything the steps collected. You do not write it, and a klyft never needs a hand-built summary form.

- A `secret` element's value is never shown back.
- A `multiselect` shows all of its values.
- Set `review = false` to suppress the section entirely.

`review = false` suppresses the screen, not the submit. The flow then ends on its last step, which carries Run in place of Next. If the steps after it are disabled, the last one anyone can reach carries it instead.

!!! warning "Nothing to confirm against"
    Without the review there is no screen between the final field and the request going out. That is the point of turning it off, and it is worth being deliberate about for a klyft that deletes something: `confirm` belongs to a view's button, so a klyft reached from the sidebar has nothing else asking.

## While it runs

Submitting replaces the form with a progress screen. There is nothing left to fill in and nothing useful to go back to, so the screen shows only what is happening: each planned request, its outcome as it arrives, and how long it took.

The whole plan is visible from the first moment rather than growing as requests finish, because a three-request flow that renders one row at a time looks like a one-request flow that keeps surprising you.

!!! note "Closing the tab"
    klyft has no database and no session: the browser holds the in-progress state and posts it back at each step. Closing the tab therefore loses a half-finished klyft. A submitted run is different, and can be followed by its id after a reload.

## `[meta]`

What someone leaves with. A klyft describes its own result, and that description becomes two things: the run's name in the run panel, and a result screen of labelled facts.

```toml title="klyfts/deploy.toml"
[meta]
title = "Deploy {{ service }} to {{ environment }}"
Service = "{{ service }}"
Environment = "{{ environment }}"
Version = "{{ version }}"
Task = "{{ task }}"   # (1)!
```

1. An output of the `deploy` submit above, so this reads something no step could have known.

| Field | Type | Meaning |
| ---------- | ---------- | ------- |
| `title` | expression | Names the run in the panel, and heads the result screen. |
| any other key | expression | One labelled row on the result screen, in the order the file writes them. |

A klyft describes itself here rather than borrowing from the requests it ran. It ran several, each with a `[meta]` block of its own, and there is no sensible way to merge them.

!!! tip "The two halves render at different moments"
    `title` renders once the steps have been walked and before the first submit goes out, so the run panel has a label while the work is still going. Every other key renders after the submits, with their outputs in scope.

So a `title` may read only what the steps collected, while the pairs may read those *and* what the submits produced. klyft checks each half against the scope it will actually have, and refuses at load if you reach for something that is not there yet:

!!! output "klyft verify" { type=danger }
    ```text
      ✗ klyfts/deploy.toml
        meta "title" reads "task", which is not in scope here

          in scope here:  environment  migrate  project  service  version
    ```

!!! danger "No credential here"
    A result is sent in the run's JSON and kept in the browser's storage, where it outlives the run. Naming a credential in `[meta]` is refused at load. Describe what the klyft produced, not what it authenticated with.

### The result screen

Once every submit has finished, the run screen offers **See results**. It goes forward only: the work has happened, and there is nothing left to change.

- A key whose expression comes out empty is left off rather than shown blank.
- A klyft that declares no keys besides `title` has no result screen, and the flow ends on the run screen.
- A failed run still has one, and leads with what went wrong. The facts its steps collected are still worth reading.

The same screen is reachable later from the run panel, from an icon on the klyft's row.

## See also

- [Form files](./form.md), for what a step renders.
- [Runs and the run panel](../concepts/runs.md), for what happens after submit.
- [The evaluation model](../concepts/model.md#submit-is-deliberately-outside-the-order), for why submit sits outside the block order.
