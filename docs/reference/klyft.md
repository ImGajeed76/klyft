---
title: klyft files
description: "A task that changes something: steps that collect, a generated review, then a submit where the writing belongs."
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
| `copy` | list of strings | empty | Give these exact `[meta]` row labels a Copy button on Results. |
| `review` | boolean or table | `true` | Whether the generated review section is shown before submit. |

## `[input]` and `[[step]]`

Buttons can supply only inputs declared by the klyft. Use a default to populate a field from an input. An inline step shares scope with the klyft. Its elements, calculations and requests run in document order and contribute values directly.

Sidebar links supply no inputs. Verification treats `default = ""`, `default = "{{ '' }}"` and `default = "{{ nil }}"` as empty for required inputs. If a required input has neither a default nor an environment source, open the klyft from a button that supplies it. **Run another** reuses the launch parameters and starts with fresh form answers.

```toml
[input]
initial_name = {}

[[step]]
title = "Name"

  [[step.element]]
  type = "text"
  name = "service"
  default = "{{ initial_name }}"
  required = true

[[step]]
title = "Settings"
form = "./settings"
pass = ["service"]
visible = "{{ service != '' }}"
```

A standalone step declares `form` and wires the file’s inputs using `pass` or `[step.input]`. Only the form’s `export` and `[output]` values return. An inline step cannot also declare a form or input wiring.

### A skipped step keeps its place

When `visible` is false, navigation skips the step in both directions. The progress indicator omits it, its requests and calculations stay idle, and its answers stay out of validation and submission. Bringing it back restores those answers.

## `[[request]]`

Place a request before the step that needs its data. The final button can also use data collected after the last visible step, including when later steps are hidden.

!!! danger "Put only reads here"
    Redrawing a step can also fetch choices for earlier steps so that their selected objects stay current. For example, if two steps each load one list, editing the second step can make two requests on each redraw. Writes belong in `[[submit]]`, which runs once.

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

When you press Run, klyft checks which steps and fields you saw. If an edit or a configuration reload reveals a new input, klyft shows it and waits for you to submit again. This also applies to fields with valid defaults or remembered answers. If a reload enables review or removes the last step, klyft shows the review page and waits for you to confirm.

Submission waits if a failed read affects an automatic answer, a validation rule, or which steps and controls you can use. This also applies when an automatic default fails to evaluate, for example when it looks up the first item of an empty list. With `review = false`, the form shows a recovered automatic answer before Run can use it. Editing a field replaces its automatic default. Independent answers remain usable.

Before the first write, klyft checks whether any submit depends on a failed read, including through a calculation or an earlier inline submit's output. An expression can supply a fallback during an outage, but that fallback cannot authorize a write. A call may skip or omit an output, so declaring a replacement alone cannot clear an earlier failure.

The first `[[submit]]` starts submission. From this point the only execution blocks allowed are `[[submit]]` and `[[compute]]`. Calls run in order, including any polling. Use a file with `use`, `pass` and `[submit.input]`, or nest a request directly under the submit.

```toml
[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

[[compute]]
task_path = "/tasks/{{ task }}"

[[submit]]
on_error = "continue"
disabled = "{{ task == nil }}"

  [submit.send]
  method = "POST"
  path = "{{ task_path }}/notify"
```

!!! warning "A failure stops the chain by default"
    `on_error = "continue"` records the failure and runs later blocks. A failed call contributes no outputs. A missing required input is an error. Only explicitly disabled calls are skipped. Successes mixed with failures produce `partial failure`. There is no automatic retry or rollback.

## The review step

Omit `review` or set it to `true` for a summary grouped by step, in declaration order. It shows toggle answers as Yes or No, masks secrets, includes disabled controls and leaves out hidden controls and steps. Set `review = false` to put the submit button on the last visible step. A klyft with no declared steps always uses a review page for the button.

If a failed read affects the generated summary, a custom review row or the confirmation prompt, klyft waits for the read to recover. Affected rows show **Unavailable**. If only a selected option’s label depends on the failed read, the generated review keeps the selected key and waits for the label. Press Run to retry. Check the restored information and confirm again to start the run.

A `[review]` table replaces the automatic summary. Its labels appear in declaration order. Expressions can read collected values before submission. References to secrets, including calculations derived from them, fail verification.

```toml
[review]
Service = "{{ service }}"
Version = "{{ version }}"

[button]
label = "Deploy"
icon = "rocket"
style = "default"
confirm = "Deploy **{{ service }}** at `{{ version }}`?"
```

`[button]` configures the final action with or without a review. Its optional confirmation reads the same collected values.

!!! warning "Use stable values in the confirmation"
    klyft checks the prompt again before submitting. If an edit or a new response changes the text, klyft shows the updated form and asks you to confirm again. A timestamp that changes on every request can prevent submission.

## While it runs

Submitting replaces the form with a progress screen. There is nothing left to fill in and nothing useful to go back to, so the screen shows only what is happening: each planned request, its outcome as it arrives, and how long it took.

The whole plan is visible from the first moment rather than growing as requests finish, because a three-request flow that renders one row at a time looks like a one-request flow that keeps surprising you.

!!! note "Closing the tab"
    klyft has no database and no session: the browser holds the in-progress state and posts it back at each step. Closing the tab therefore loses a half-finished klyft. A submitted run is different, and can be followed by its id after a reload.

## `[meta]`

What someone leaves with. A klyft describes its own result, and that description becomes two things: the run's name in the run panel, and a result screen of labelled facts.

```toml title="klyfts/deploy.toml"
[meta]
title = "Deploy {{ service }} to {{ project }}/{{ environment }}"
Project = "{{ project }}"
Service = "{{ service }}"
Environment = "{{ environment }}"
Version = "{{ version }}"
"Deployment ID" = "{{ deployment_id }}"   # (1)!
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
      Error    klyfts/deploy.toml
               meta "title" reads "deployment_id", which is not in scope here
                 in scope here:  environment  migrate  project  service  version
    ```

!!! danger "No credential here"
    A result is sent to the browser and kept in its storage, where it outlives the run. Naming a credential in `[meta]` is refused at load. Describe what the klyft produced, not what it authenticated with.

### Copying public and one-time results

Skiff returns a deployment ID and a demo API key when a deployment starts. The request declares both outputs. The klyft decides which to keep.

```toml title="requests/deploy.toml, output excerpt"
[output]
deployment_id = "{{ response.data.id }}"
api_key = "{{ response.data.api_key }}"
```

```toml title="klyfts/deploy.toml, result settings"
# Set copy at the top of the file, before any tables.
copy = ["Deployment ID"]

[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

  [submit.once]
  "API key" = "api_key"

[meta]
"Deployment ID" = "{{ deployment_id }}"
```

Each entry in `[submit.once]` maps a label to one output name of that submit. Use a nonempty string output. klyft takes the value out of the submit outputs before updating the scope, so it cannot be read by later steps or saved through `[meta]`. Each label must be unique. A skipped or failed submit produces no private values. If secret redaction would change a value, klyft omits it so you cannot copy a partial key.

!!! warning "Save the value before leaving"
    Only the browser that submitted the run can retrieve the private value. Opening Results leaves it masked. **Copy** retrieves it without showing it. **Reveal** lets you see it and copy manually. If the browser has no clipboard API, only **Reveal** appears for a private value. If the browser denies a copy after retrieval, you can retry on the same page. The first retrieval removes the server copy, even if the connection drops. You can still hide, reveal or copy it in that page until you reload or leave. Changing the result settings on the same klyft applies to future runs. Unclaimed values expire after 15 minutes or on server restart. **Forget** clears the browser cookie needed to retrieve them.

    Keep sensitive data out of ordinary metadata, other outputs and error messages. Copying puts the value on your system clipboard. The issuing API controls how long the key itself works.

### The result screen

Once every submit has finished, the run screen offers **See results**. It goes forward only: the work has happened, and there is nothing left to change.

- A key whose expression comes out empty is left off rather than shown blank.
- A klyft needs at least one metadata row besides `title` or a `[submit.once]` entry to offer Results.
- A failed run still has one, and leads with what went wrong. The facts its steps collected are still worth reading.

Choose **Results** on the klyft’s row in the Runs panel to return to this screen. Expand **What ran** to see the individual steps. A chevron marks each step that has recorded metadata or a message. Select that step to open the same details dialog as in Runs.

## See also

- [Form files](./form.md), for what a step renders.
- [Runs and the run panel](../concepts/runs.md), for what happens after submit.
- [The evaluation model](../concepts/model.md#submit-is-deliberately-outside-the-order), for why submit sits outside the block order.
