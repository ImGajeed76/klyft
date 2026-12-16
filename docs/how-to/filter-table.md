---
title: Filter a table
description: Switch Skiff’s search from service to project and keep the counts in sync with the table.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/filter-table
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 4m

  status: stable

  aliases: [filter, search, table, compute, url filter, view filter]
  prev: ./connect/authenticate.md
  next: ./row-action.md
---

# Filter a table

In the [running Skiff example](../tutorial/overview.md), open **Deployments** and type `api` in **Filter by service**. The sample data has three live deployments of that service.

??? info "See the original service filter"
    ![Filtering by api leaves three live deployments across Atlas and Beacon.](../images/filter-table/filter-light.webp){ .light-only }
    ![Filtering by api leaves three live deployments across Atlas and Beacon.](../images/filter-table/filter-dark.webp){ .dark-only }

## Search by project instead

In `skiff/views/deployments.toml`, change the label and the field that `filter` checks. Keep the name `filtered` so the three counts and the table still use the same rows.

!!! diff "skiff/views/deployments.toml"
    ```toml linenums="7"
    [[element]]
    name = "search"
    type = "text"
    label = "Filter by service"
    url = true

    [[compute]]
    filtered = "{{ filter(deployments ?? [], .service contains search) }}"
    ```

    ```toml linenums="7"
    [[element]]
    name = "search"
    type = "text"
    label = "Filter by project"
    url = true

    [[compute]]
    filtered = "{{ filter(deployments ?? [], .project contains search) }}"
    ```

The `[[compute]]` block runs after the search box and before the widgets. If the request returns no list, `?? []` supplies an empty one.

## Check the results

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Refresh **Deployments** and replace `api` with `beacon` in **Filter by project**. The sample table now shows five rows, all for Beacon. **Live** reads **3** and **Building** reads **1**.

With `url = true`, the address ends in `?search=beacon`. Open it in another tab to check that the filter sticks.
