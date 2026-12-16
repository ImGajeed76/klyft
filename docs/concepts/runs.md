---
title: Runs and the run panel
description: Closing a tab leaves a submitted run active. The server keeps its results separately from your browser’s run history.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/runs
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 3m

  status: stable

  aliases: [runs, run panel, outcomes, polling, async, task panel, history]
  prev: ./credentials.md
  next: ../reference/cli.md
---

# Runs and the run panel

Reopen klyft in the same browser and expand **Runs**. If you return while the result is still available, the browser saves the outcome in your history.

## Status, steps and outcomes

A request row opens its details. A workflow row expands to show each step’s outcome and duration. **Results** appears when the workflow defines public result fields or one-time values.

| Outcome | Meaning |
| --- | --- |
| `ok` | The request ran and succeeded. |
| `failed` | The API refused the call or its response failed the `success` check. |
| `error` | The request could not be sent or parsed (for example DNS or TLS). |
| `timed out` | klyft stopped waiting. Upstream work may continue and is never cancelled. |
| `skipped` | Disabled, or a collection request waiting for a required input. |
| `partial failure` | A klyft submit chain had both successful and failed steps. |
| `lost` | The server restarted or the result expired before this browser received the outcome. |

## Results and retention

The server keeps active runs in memory. When a new run starts, klyft removes results that finished more than 15 minutes ago. Restarting klyft clears all runs. Anyone with a result link can read its public rows.

[One-time values](../how-to/copy-results.md) are separate. Only the submitting browser can retrieve them. Unclaimed values expire 15 minutes after completion or on restart.

Your browser keeps up to 100 entries, with a limit of 768 KiB for the encoded history. Entries include titles, details, timings, outcomes and messages. Private one-time values stay out of history.

## Clearing history

**Clear runs** removes the list from this browser. Active runs continue. **Forget** also clears saved credentials and the cookie needed to retrieve one-time values.
