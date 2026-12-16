---
title: Change the dashboard theme
description: Change the dashboard colours and corner radius for both light and dark mode.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/theme
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 3m

  status: stable

  aliases: [theme, colors, colours, palette, accent, radius, preset]
  prev: ./copy-results.md
  next: ./run/systemd.md
---

# Change the dashboard theme

In the [Skiff example](../tutorial/overview.md), replace the `[theme]` preset near the end of the file. Leave `[constants.tones]` in place. If your project has no `[theme]` block, add the new one.

!!! diff "skiff/klyft.toml"
    ```toml linenums="66"
    [theme]
    preset = "bfDCFCGh6"
    ```

    ```toml linenums="66"
    [theme]
    base_color = "zinc"
    accent = "emerald"
    radius = "default"
    ```

`base_color` sets the neutral colours, `accent` colours primary buttons and charts, and `radius` controls the corners. See [theme settings](../reference/klyft-toml.md) for available values.

## Reload the dashboard

Use the directory of your running project in both commands.

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Refresh the browser. In Skiff, the primary buttons and the **Usage** chart now use emerald in both modes.
