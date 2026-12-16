---
title: The evaluation model
description: The order of blocks in a file determines which answers, calculations and API results each block can use.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/model
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 3m

  status: stable

  aliases: [evaluation, evaluation order, state, document order, top to bottom, dependency graph, recomputation]
  prev: ../how-to/run/known-issues.md
  next: ./wiring.md
---

# The evaluation model

klyft reads a file from top to bottom. A block can use earlier values. If two blocks write the same name, later blocks see the most recent value.

In Skiff, choosing **Atlas** makes its ID available to the **Target** form. That form fetches environments before drawing its dropdown. Move the lookup below the dropdown and `klyft verify` rejects the reference to `environments`.

## One pass through a view

The **Live** count reads `filtered`, so it changes with the search box.

```toml title="views/deployments.toml" hl_lines="11 17"
[[request]]
use = "./list-deployments"

[[element]]
name = "search"
type = "text"
label = "Filter by service"
url = true

[[compute]]
filtered = "{{ filter(deployments ?? [], .service contains search) }}"

[[widget]]
type = "stat"
span = 4
label = "Live"
value = "{{ len(filter(filtered, .status == 'live')) }}"
```

## What runs again

An edit or refresh starts another pass. Each block replaces its previous output. A `[[compute]]` block can save an intermediate result under a separate name.

Going back and changing Atlas to Corvus gives the environment list a different project ID. If a successful lookup proves a choice is gone, klyft clears it. If the lookup fails, klyft keeps the key for retry and withholds the answer from dependent blocks. See [choice rules](../reference/form.md#choices).

## What waits for submission

Collection requests can run again on redraw and when you submit. Keep them read-only. A workflow starts its first `[[submit]]` only after validation and any required review. Calculations after that point run as part of the [submit chain](../reference/klyft.md).
