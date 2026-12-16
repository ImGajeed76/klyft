---
title: Wiring and scope
description: Follow a project ID across form and request files to see where values come from and which names are available.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/wiring
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 3m

  status: stable

  aliases: [wiring, scope, inputs, outputs, explicit wiring, call site, builtins, response, row]
  prev: ./model.md
  next: ./expressions.md
---

# Wiring and scope

A standalone form or request can read its own inputs and constants, shared constants under `global`, and the outputs of [earlier blocks](./model.md). It cannot read local names from the file that called it. Inline steps and requests share their caller’s scope.

## Follow the project ID

The Project form holds the whole selected object. Its `[output]` returns just the ID under the name `project`.

```toml title="forms/project.toml, final block"
[output]
project = "{{ project?.id }}"
```

The first step makes that ID available to the workflow. The second step forwards it to the Target form. `pass = ["project"]` is shorthand for `input = { project = "{{ project }}" }`.

```toml title="klyfts/deploy.toml" linenums="5" hl_lines="8"
[[step]]
title = "Project"
form = "./project"

[[step]]
title = "Target"
form = "./target"
pass = ["project"]
```

Target declares the input and passes it on to the request that lists environments. Without the second `pass`, that request would have no project ID.

```toml title="forms/target.toml" linenums="3" hl_lines="6"
[input]
project = { required = true }

[[request]]
use = "./list-environments"
pass = ["project"]
```

Only names in `[output]` return from a request. A form can also use `export` to return controls unchanged. Repeating a name across `pass` and `input`, or across `export` and `output`, fails verification.

## Built-in names and relative paths

Using a built-in name outside its valid place fails at load.

| Name | Available in | Holds |
| --- | --- | --- |
| `global` | Any expression | Public constants from `[constants]` in `klyft.toml`. |
| `response`, `http_status` | Request `[output]`, `[meta]`, `success`, `error`, and `[poll]` | Parsed body and HTTP status beside it. |
| `poll` | Polling request conditions, final `[output]`, and `[meta]` | Latest poll attempt (`response`, `http_status`, and poll outputs). |
| `row`, `index` | Table column `value`, `tone`, `disabled`, action `confirm` and `input`, `row_name`, `bar` `value` and `tone`, `sparkline` `value` | Current item and position. Unavailable in column `visible`. |
| `option` | `option_key`, `option_label`, `option_disabled` | Current choice item. |
| `credential` | Request `path`, `[send.header]`, `[send.query]`, `[send.body]`, and credential `value` | Configured credentials by name. |

Per-item expressions read both item fields (`row.service`) and surrounding scope (`search`). Verification catches unknown root names at load, while remote API fields are checked when data arrives.

References starting with `./` resolve inside the caller's namespace for the target kind. `form = "./target"` resolves to `forms/target.toml` from `klyfts/deploy.toml`, or `ops/forms/target.toml` from `ops/klyfts/deploy.toml`. Bare names like `target` or `ops/target` resolve from the project root.
