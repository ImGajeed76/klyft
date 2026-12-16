---
title: The evaluation model
description: Blocks run strictly top to bottom and affect only what comes after them. State is the merge of what each block produced. That one rule is why klyft needs no cycle detection and can check your wiring before a browser ever loads the page.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/model
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 5m

  status: stable

  aliases: [evaluation, evaluation order, state, document order, top to bottom, dependency graph, recomputation]

  prev: ./overview.md
  next: ./wiring.md
---

# The evaluation model

!!! info "In one line"
    Blocks run in the order you wrote them, each one sees only what came before it, and state is everything the earlier blocks produced.

There is one rule in klyft. Everything else follows from it, so it is worth reading once properly rather than picking up by trial and error.

## Order is the semantics

A form, a klyft and a view are the same shape: an ordered sequence of blocks. In a form the blocks are controls and requests, in a view they are widgets and requests, in a klyft they are steps and requests.

They execute strictly top to bottom, and **a block affects only what comes after it**.

```toml title="forms/pick-environment.toml" hl_lines="4 10 15"
[[element]]
name = "project"
type = "select"
options = "{{ ['atlas', 'beacon', 'corvus'] }}"

[[request]]
use = "list-environments"

[request.input]
project = "{{ project }}"     # (1)!

[[element]]
name = "environment"
type = "select"
options = "{{ environments }}" # (2)!
```

1. `project` exists here because the element above it declared that name. Nothing else put it in scope.
2. `environments` exists because the request above it named that output. Move this element above the request and the name is simply not there yet.

```mermaid
graph LR
    A["element: project"] --> B["request: list-environments"]
    B --> C["element: environment"]
    A -. "project" .-> B
    B -. "environments" .-> C
```

!!! danger "Reversing two blocks is not a different behaviour"
    Putting the `environment` element above the request does not produce a dropdown that fills in later. It produces a load error, because `environments` is not in scope at that point. klyft would rather refuse to start than render a page whose controls quietly never populate.

## State is the merge of block outputs

Each block's output is stored against that block. The state visible at block N is the merge of the outputs of blocks 0 through N-1, with later blocks winning where names collide.

Re-running a block **replaces** its output rather than adding to it. Change the `project` dropdown and the request below runs again; everything it produced last time is discarded. It cannot leave a stale `environments` behind for the element underneath to show.

## When a choice depends on an API

Imagine you selected Production. The next refresh might tell you several different things.

| What the refresh established | What happens to the selection |
| --- | --- |
| The list could not load | Keep the key for retry. Withhold the answer from dependent operations. |
| The list loaded and Production is gone | Clear the selection, even if another default is available. |
| A rule for disabled options failed | Drop keys proven absent or disabled. Keep the others for retry. |
| The key is valid but its label failed | A lookup can still use the key. An action that needs the displayed identity waits. |

An API can return an empty list successfully. Looking up `{{ items[0].id }}` in that list still fails. Whether the lookup happens in a calculation, a step input or a form input default, a label that needs the missing ID shows **Unavailable**. The verified selection stays in place for retry.

## Why the constraint is worth it

Writing blocks in order sounds like a small restriction. What it buys:

!!! cards { cols=2 }
    - **No cycles, ever**{ type=check icon=git-fork }
      The dependency graph is a total order by construction. Nothing to detect, no fixpoint to iterate towards, and no way to write two blocks that wait for each other.

    - **One evaluation pass**{ type=check icon=play }
      klyft walks the file once. There is no re-entry and nothing settles.

    - **Scope is knowable without running**{ type=check icon=scan-search }
      klyft computes the exact names in scope at any block by reading files. That is what lets `klyft verify` catch a typo before a browser does.

    - **Recomputation is obvious**{ type=check icon=refresh-cw }
      When a value changes, blocks after it re-run and blocks before it do not. Nothing has to work out what might have been affected.

??? note "Why not a dependency graph, like a spreadsheet?"
    A spreadsheet lets any cell reference any other, so it needs cycle detection, a topological sort, and a story for what happens when the sort is impossible. Those are real costs paid by the author too: a circular reference in a spreadsheet is a puzzle to unpick.

    Document order gives the same expressive power for this job at none of that cost. The cases it rules out, a field depending on a field below it, are cases that could not have a defined answer anyway.

## What each kind contributes

The rule is the same everywhere; only the vocabulary changes.

| Kind | Blocks, in order | What a block adds to state |
| ---- | ---------------- | -------------------------- |
| `form` | `[[element]]`, `[[request]]`, `[[compute]]` | Answers and named results. |
| `view` | Form blocks plus `[[widget]]` and `[[section]]` | Filters add answers. Widgets display the current values. Sections start rows. |
| `klyft` | `[[step]]`, `[[request]]`, `[[compute]]`, then `[[submit]]` and `[[compute]]` | Inline steps share scope. Standalone forms and requests contribute only declared outputs. |

## Saving a calculation

A `[[compute]]` assignment runs once when the walk reaches it. Later blocks read the saved value. Assignments in a block run in the order you wrote them.

```toml
[[request]]
use = "./list-live"

[[compute]]
live = "{{ len(deployments) }}"

[[request]]
use = "./list-archived"

[[compute]]
archived = "{{ len(deployments) }}"
total = "{{ live + archived }}"
```

Both requests return `deployments`. The second replaces the list while `live` still holds the first count. A fresh walk recomputes both counts.

## Submission starts at the first submit

A step or collection request after the first `[[submit]]` is a verification error. Calculations after that point run during submission and can read earlier submit outputs. The title in `[meta]` reads collected values before the first submit. Remaining entries read the available results when the chain ends.

```mermaid
graph LR
    S1["step: pick target"] --> S2["step: choose size"]
    S2 --> R["review"]
    R --> T["meta title: names the run"]
    T --> SUB["submit: where writes belong"]
    SUB --> M["the rest of meta: the result"]
```

That separation is the shape a klyft is meant to have: submit is where the writing belongs, so there is one path that changes something and one place that records what it did.

It is a convention, not a guarantee. klyft cannot tell a read from a write, because the method is no guide to what a request does, so a `[[request]]` between steps is a request klyft will run whenever the step draws. Putting one there is telling klyft to fire it on every keystroke.

## See also

- [Wiring and scope](./wiring.md), for how a value crosses from one unit into another. Nothing is inherited.
- [Expressions](./expressions.md), for what goes between the braces.
- [`klyft verify`](../reference/cli.md#klyft-verify), which is this model used as a checker.
