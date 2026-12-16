---
title: Connect an API endpoint
description: Turn a list of JSON objects from your API into a table with one row per object.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/connect-api
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 5m

  status: stable

  aliases: [connect api, init, first table, get endpoint, response data]
  prev: ../../tutorial/overview.md
  next: ./authenticate.md
---

# Connect an API endpoint

Start with a GET endpoint returning a list of objects, then create a project.

```bash
klyft init dashboard
```

This writes `dashboard/klyft.toml` and `dashboard/views/overview.toml` offline, without overwriting an existing project.

## Set the API address

Set `base_url` to your API’s address, including any shared prefix like `/v1`. To use this example unchanged, run `klyft demo --api-only` in another terminal.

!!! diff "dashboard/klyft.toml"
    ```toml
    title = "My dashboard"

    # Replace this URL with the base URL of your API.
    [api]
    base_url = "https://example.invalid"

    [[sidebar]]
    name = "Overview"
    view = "overview"
    ```

    ```toml
    title = "Deployments"

    [api]
    base_url = "http://127.0.0.1:8500/v1"

    [[sidebar]]
    name = "Overview"
    view = "overview"
    ```

## Match the response

Replace `dashboard/views/overview.toml` with this file. Match each column to a field in the response.

```toml title="dashboard/views/overview.toml" hl_lines="5 8"
title = "Deployments"

[[request]]
[request.send]
path = "/deployments"

[request.output]
deployments = "{{ response.data }}"  # (1)!

[[widget]]
type = "table"
label = "Deployments"
source = "{{ deployments }}"

[[widget.column]]
label = "Service"
value = "{{ row.service }}"

[[widget.column]]
label = "Status"
value = "{{ row.status }}"

[[widget.column]]
label = "Version"
value = "{{ row.version }}"
mono = true
```

1. Skiff returns the list inside `data`. For a top-level array, use `deployments = "{{ response }}"`.

Relative paths append to `base_url`, so `/deployments` sends `GET /v1/deployments`.

## Verify and run

If another dashboard is using port 55938, add `-p 8080` to the `serve` command.

```bash
klyft verify ./dashboard
klyft serve ./dashboard
```

Expect `2 files checked` with zero errors. Open the printed URL to see one row per deployment.

On `401` or `403`, see [Authenticate with a per-user token](./authenticate.md).
