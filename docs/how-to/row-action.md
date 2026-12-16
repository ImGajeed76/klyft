---
title: Add a row action
description: Give each deployment a rollback button that asks for confirmation and sends the selected row’s ID.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/row-action
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 5m

  status: stable

  aliases: [row action, table button, actions column, confirm, rollback, row_name]
  prev: ./filter-table.md
  next: ./dependent-choices.md
---

# Add a row action

In the [running Skiff example](../tutorial/overview.md), open `views/deployments.toml`. The **Roll back** action already exists. Adapt these blocks in place.

## Identify the deployment

Service names repeat. Skiff’s `row_name` identifies the project, environment and version as well as the service.

```toml title="views/deployments.toml" linenums="49"
row_name = "{{ row.project }}/{{ row.environment }}/{{ row.service }} · {{ row.version }}"
```

## Send the row ID

Skiff uses the deployment ID in the URL and the service name in **Runs**. Keep the [polling settings](./poll-a-long-operation.md) below this block.

```toml title="requests/rollback.toml" linenums="3" hl_lines="7"
[input]
deployment = { required = true }
service = { required = true }

[send]
method = "POST"
path = "/deployments/{{ deployment }}/rollback"
```

In the **Actions** column, keep **Redeploy** in place. The **Roll back** action follows it. Its `input` maps the selected row to the request’s two inputs.

```toml title="views/deployments.toml" linenums="93" hl_lines="6 7"
    [[widget.column.action]]
    label = "Roll back"
    icon = "undo-2"
    style = "destructive"
    request = "./rollback"
    confirm = "Roll back **{{ row.service }}** in **{{ row.project }}/{{ row.environment }}** to the version before `{{ row.version }}`?"
    input = { deployment = "{{ row.id }}", service = "{{ row.service }}" }
```

`style = "destructive"` colours the button red. `confirm` asks the user before klyft sends the request. See [View files](../reference/view.md) for single-button columns, action menus, and button styles.

## Verify and test the confirmation

```bash
klyft verify ./skiff
klyft apply ./skiff
```

On **Deployments**, choose **Roll back**. Check the target in the question, then select **Cancel**. klyft sends no rollback request.
