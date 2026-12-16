---
title: Edit the Skiff example
description: Edit a dashboard label and reload your changes while the simulated deployment API keeps running.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/tutorial/overview
  type: tutorial

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 8m

  status: stable

  aliases: [tutorial, getting started, quickstart, skiff, export, apply, reload]
  prev: ../how-to/start/install.md
  next: ../how-to/connect/connect-api.md
---

# Edit the Skiff example

[Install klyft](../how-to/start/install.md) and stop `klyft demo` if port `55938` is busy.

## Export Skiff and rename a stat

Export Skiff to `./skiff` and verify it offline.

```bash
klyft demo --export ./skiff
klyft verify ./skiff
```

The export creates 16 TOML files. `klyft verify` passes with one expected warning about unsupported theme preset fields.

In `skiff/views/deployments.toml`, find the `Overview` section and rename the **Live** stat. Keep the status check as `'live'` so it counts the same deployments.

!!! diff "skiff/views/deployments.toml"
    ```toml linenums="21"
    [[widget]]
    type = "stat"
    span = 4
    label = "Live"
    value = "{{ len(filter(filtered, .status == 'live')) }}"
    ```

    ```toml linenums="21"
    [[widget]]
    type = "stat"
    span = 4
    label = "Running"
    value = "{{ len(filter(filtered, .status == 'live')) }}"
    ```

## Run your copy

```bash
klyft demo ./skiff
```

This starts your dashboard and a private Skiff API together. Open the printed URL, enter a made-up username and token, then choose **Unlock**. Look for **Running** on the **Deployments** page.

## Reload an edit

Leave the demo running. Change the label back to `Live` and save the file. In another terminal, run this from the directory containing `skiff`.

```bash
klyft apply ./skiff
```

After `Reload requested`, refresh the page. **Live** returns and your simulated deployments stay in place. Press Ctrl+C in the first terminal to stop the demo and clear its data.
