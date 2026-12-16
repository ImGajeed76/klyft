---
title: Copy and retrieve results
description: Let users copy a deployment ID and retrieve a masked API key once from Results.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/copy-results
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: intermediate
  time_estimate: 5m

  status: stable

  aliases: [copy, once, one-time, results, api key, secret output]
  prev: ./poll-a-long-operation.md
  next: ./theme.md
---

# Copy and retrieve results

The [Skiff example](../tutorial/overview.md) already includes these settings. Its simulated deployment returns an ID and a key in the initial response.

## Name the request outputs

```toml title="requests/deploy.toml" linenums="36" hl_lines="3 4"
[output]
task = "{{ response.data.task }}"
deployment_id = "{{ response.data.id }}"
api_key = "{{ response.data.api_key }}"
```

## Make the ID copyable

At the top of the [deployment workflow](./deploy.md), `copy` names a public result row.

```toml title="klyfts/deploy.toml" linenums="1" hl_lines="3"
title = "Deploy"
icon = "rocket"
copy = ["Deployment ID"]
```

The label must match the row in `[meta]` at the end of the file.

```toml title="klyfts/deploy.toml" linenums="30" hl_lines="7"
[meta]
title = "Deploy {{ service }} to {{ project }}/{{ environment }}"
Project = "{{ project }}"
Service = "{{ service }}"
Environment = "{{ environment }}"
Version = "{{ version }}"
"Deployment ID" = "{{ deployment_id }}"
```

## Keep the key private

Under the first `[[submit]]`, map a label to the output name. klyft removes `api_key` before later submits and `[meta]` can read it.

```toml title="klyfts/deploy.toml" linenums="18" hl_lines="5 6"
[[submit]]
use = "./deploy"
pass = ["project", "environment", "service", "version"]

  [submit.once]
  "API key" = "api_key"
```

## Check Results

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Run a new deployment and choose **See results**. Copy the **Deployment ID**. You can copy it again whenever you reopen Results.

!!! warning "Save the API key before leaving Results"
    Only the submitting browser can retrieve the key. Choose **Copy** to keep it hidden or **Reveal** to read it. After either action, reloading the page shows **Already retrieved**.

![Results with a copy button for the deployment ID and separate reveal and copy buttons for the masked API key.](../images/copy-results/results-light.webp){ .light-only }
![Results with a copy button for the deployment ID and separate reveal and copy buttons for the masked API key.](../images/copy-results/results-dark.webp){ .dark-only }
