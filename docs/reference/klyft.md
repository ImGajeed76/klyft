---
title: klyft files
description: Look up the settings that connect form steps to API calls and control what appears on Review and Results.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/klyft
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 9m

  status: stable

  aliases: [klyft file, klyfts, step, steps, submit, review, wizard, multi-step, once, copy]
  prev: ./form.md
---

# klyft files

Each workflow in `klyfts/<id>.toml` needs at least one `[[step]]` or `[[submit]]`. Skiff’s [deployment workflow](../../examples/skiff/klyfts/deploy.toml) uses both.

## Top-level fields

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `title` | string | the file ID | Page heading and sidebar label. |
| `icon` | string | none | [Lucide](https://lucide.dev/icons) icon name. Unknown names warn and draw a fallback box. |
| `review` | boolean or `[review]` table | `true` | Controls the pre-submit review screen. |
| `copy` | list of strings | empty | Exact `[meta]` labels (not `title`) with a **Copy** button on Results. Must precede the first table, with no duplicates. |
| `[constants]` | table | empty | Static values in local scope. `{{` expressions and `global` shadowing fail verification. |
| `[input]` | table of declarations | empty | Launch parameters from buttons (`required`, `default`, `env` as in [Request files](./request.md)). |

Sidebar links pass no inputs, so open klyfts with a required input lacking `default` or `env` from a button. `default = ""`, `"{{ '' }}"`, and `"{{ nil }}"` count as empty for required inputs. **Run another** reuses launch parameters with fresh answers.

## Steps and collection requests

Before the first `[[submit]]`, `[[step]]`, `[[request]]`, and `[[compute]]` interleave in document order as `[[...]]` tables, not inline arrays.

| `[[step]]` field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `title` | string | none | Step heading and progress label. |
| `form` | form ID | none | Standalone form from `forms/` (`./` resolves from the klyft's directory). |
| `input` | table (`[step.input]`) | empty | Wires form inputs. Inputs without `default` or `env` must be wired. |
| `pass` | list of strings | empty | Forwards same-named scope variables to `[step.input]`. |
| `visible` | expression | `true` | Includes step in navigation, validation, and submission when true. |

Only a standalone form's `export` and `[output]` values return to klyft scope.

Inline steps nest `[[step.element]]`, `[[step.compute]]`, and `[[step.request]]` under `[[step]]` ([Form files](./form.md)), share klyft scope, and cannot set `form`, `input`, or `pass`.

```toml title="klyfts/deploy.toml, standalone steps"
[[step]]
title = "Project"
form = "./project"

[[step]]
title = "Target"
form = "./target"
pass = ["project"]
```

Hidden steps (`visible` false) skip in both directions, disappear from progress, stay idle, and drop from validation and submission. Showing them restores answers.

Collection `[[request]]` blocks must precede what reads them (`use`, `pass`, `input`, `disabled`, inline `send` in [Request files](./request.md)). The submit button also reads data fetched after the last visible step, even when later steps are hidden.

!!! danger "Put only reads before `[[submit]]`"
    Redrawing a step can re-fetch earlier choice lists, and Run re-runs every collection `[[request]]` before writing. Keep mutations in `[[submit]]`.

## Review and `[button]`

| `review` setting | Behavior |
| --- | --- |
| omitted or `true` | Generated summary by step in order. Shows toggles as Yes/No, masks secrets, includes disabled controls, and omits hidden controls and steps. |
| `false` | Moves submit to the last visible step. Workflows without steps still show Review. |
| `[review]` table | Custom `Label = "{{ expr }}"` rows over collected values. Reading `secret` or derived values fails verification. |

`[button]` configures the submit button, with or without review.

| `[button]` field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `label` | plain text | `"Run"` | Button text. `{{` expressions fail verification. |
| `icon` | string | none | Lucide icon before label. |
| `style` | string | `default` | `default`, `secondary`, `destructive`, `outline`, `ghost`, or `link`. |
| `confirm` | value | none | Confirmation question over collected values. Supports inline formatting. Secrets fail verification. |

```toml title="klyfts/deploy.toml, custom review and button example"
[review]
Service = "{{ service }}"
Version = "{{ version }}"

[button]
label = "Deploy"
icon = "rocket"
style = "default"
confirm = "Deploy **{{ service }}** at `{{ version }}`?"
```

If a failed read affects the summary, `[review]`, or `[button].confirm`, affected rows show **Unavailable** and submission waits. If only an option's label fails, the key stays selected until recovery. Press Run to retry, then confirm again.

!!! warning "Use stable values in `[button].confirm`"
    `confirm` re-evaluates on submit. If an edit or fresh response changes the prompt, klyft redraws and asks again, so changing values like timestamps can block submission.

## `[[submit]]` and availability

After the first `[[submit]]`, only `[[submit]]` and `[[compute]]` blocks are allowed. Others fail verification.

`[[submit]]` blocks run in order (including polling) with [Request files](./request.md) keys (`use`, `pass`, `[submit.input]`, `disabled`, or inline `send`/`response`/`poll`/`output`/`meta`), plus two submit-only keys.

| Submit-only key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `on_error` | string | `"stop"` | `"stop"` halts on failure. `"continue"` records it and runs the rest. |
| `[submit.once]` | table | empty | Maps unique, nonempty labels to this submit's outputs for one-time private delivery. |

```toml title="klyfts/deploy.toml, submit chain example" hl_lines="7"
[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

[[submit]]
use = "./run-migrations"
on_error = "continue"
disabled = "{{ !migrate }}"
pass = ["project", "environment"]
```

### Submission availability checks

Before the first write, klyft checks that the user saw current, verified inputs.

- **Unseen controls or steps.** If an edit or reload reveals a new input (even with a default or remembered answer), klyft shows it and waits. Reloads enabling review or removing the last step show review for confirmation.
- **Failed collection reads.** Submission waits if a failed read affects an automatic answer, validation, visibility, or disabled state, or if a default fails. With `review = false`, recovered defaults appear before Run submits. Manual edits replace defaults, and independent answers stay usable.
- **Failed submit dependencies.** Any submit depending on a failed read (including via `[[compute]]` or an earlier inline submit's output) blocks the first write. Fallbacks during outages cannot authorize writes.

### Error handling and execution

With `on_error = "continue"`, failed calls emit no outputs, missing required inputs error, only `disabled` calls skip, and mixed results end as `partial failure`. There is no automatic retry or rollback.

Submitting shows a progress screen listing all planned submits, updating outcomes and durations live. Unsubmitted answers live only in browser posts, so closing the tab discards them. Submitted runs continue server-side and reopen by ID (see [Runs](../concepts/runs.md)).

## Results

| `[meta]` key | Scope at evaluation | Meaning |
| --- | --- | --- |
| `title` | Collected values before first submit | Names the run in Runs and heads Results. Reading submit outputs fails verification. |
| any other key | Collected values plus public submit outputs after completion | Labelled Results row in file order. Empty values are omitted. |

`[meta]` persists in browser run history, so verification rejects credentials and values carrying `secret` elements.

### Copy and one-time values

`[submit.once]` allows one retrieval from the server. After that, you can reveal or copy the value again on the same page until you reload or leave.

| Mechanism | Declared at | Persistence | Availability |
| --- | --- | --- | --- |
| `copy = ["Label"]` | Top of file (before first table) | Public run details | Can be copied whenever Results is available. |
| `[submit.once]` | Under a `[[submit]]` | Server memory only (never in scope, `[meta]`, or history) | Claimable once by the submitting browser within 15 minutes. |

```toml title="klyfts/deploy.toml, result settings excerpt" hl_lines="1 7 8"
copy = ["Deployment ID"]

[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

  [submit.once]
  "API key" = "api_key"

[meta]
"Deployment ID" = "{{ deployment_id }}"
```

- Each label must be unique and refer to one nonempty string output of that submit. The name must be new to the workflow. Later submits, computations and `[meta]` cannot read the value.
- Skipped or failed submits return no one-time values. klyft also omits any value that secret redaction would change.
- Opening Results leaves the value masked. **Copy** retrieves it without showing it. **Reveal** displays it and works even when the browser lacks clipboard support.
- The server erases its copy on retrieval, even if the connection drops. Unclaimed values expire after 15 minutes or a restart. **Forget** clears the cookie needed to retrieve them.
- Changes to `copy` and `[submit.once]` apply to future runs only.

### Result screen behavior

**See results** (and **Results** in Runs) appears with any `[meta]` row besides `title` or any `[submit.once]` entry. Failed runs still offer Results, error first then collected facts. Expanding **What ran** lists executed steps, and selecting a step with a chevron opens its details.
