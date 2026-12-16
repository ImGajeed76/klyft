---
title: Load dependent choices
description: Use a project selection to load only the environments that belong to that project.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/dependent-choices
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 5m

  status: stable

  aliases: [dependent dropdown, select options, option_key, option_label, cascading select]
  prev: ./row-action.md
  next: ./deploy.md
---

# Load dependent choices

In the [Skiff example](../tutorial/overview.md), `forms/project.toml` exports the project ID. The **Target** step in `klyfts/deploy.toml` passes it to the next form with `pass = ["project"]`. The following blocks are already in the export.

## Fetch the project’s environments

```toml title="requests/list-environments.toml"
[input]
project = { required = true }

[send]
path = "/projects/{{ project }}/environments"

[output]
environments = "{{ response.data }}"
```

In `forms/target.toml`, the request runs before the dropdown so `environments` is available. The `pass` line forwards the form’s project ID.

```toml title="forms/target.toml" linenums="3" hl_lines="6"
[input]
project = { required = true }

[[request]]
use = "./list-environments"
pass = ["project"]
```

## Show names and return IDs

```toml title="forms/target.toml" linenums="10" hl_lines="7 8"
[[element]]
name = "environment"
type = "select"
label = "Environment"
help = "Project: **{{ project }}**"
options = "{{ environments }}"
option_key = "{{ option.id }}"  # (1)!
option_label = "{{ option.name }}"  # (2)!
required = true

  [element.messages]
  required = "Pick an environment"
```

1. The browser submits this unique, nonempty key. klyft uses it to find the whole environment object.
2. The dropdown displays this name.

Keep the other controls in place. At the end of the file, return the selected ID. While the dropdown is empty, `environment?.id` returns `nil`.

```toml title="forms/target.toml" linenums="48"
[output]
environment = "{{ environment?.id }}"
```

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Choose **Deploy**, select **Atlas** and click **Next**. The environment list offers Production, Staging and Preview. Choose **Staging**.

![Skiff’s Target step with Staging selected for the Atlas project and worker service.](../images/dependent-choices/target-light.webp){ .light-only }
![Skiff’s Target step with Staging selected for the Atlas project and worker service.](../images/dependent-choices/target-dark.webp){ .dark-only }

Go back and select **Corvus**. Only Staging remains.
