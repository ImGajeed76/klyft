---
title: Poll a long-running operation
description: Wait for a job to finish and report whether it succeeded, even when the first request returns immediately.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/poll-a-long-operation
  type: how-to

  applies_to:
    - klyft
    - async-api

  language: en
  difficulty: intermediate
  time_estimate: 5m

  status: stable

  aliases: [poll, polling, async, long running, task id, job id, wait for completion]
  prev: ./deploy.md
  next: ./copy-results.md
---

# Poll a long-running operation

Skiff’s `POST /deployments` returns a task ID. In the [running example](../tutorial/overview.md), adapt the existing status request and poll block to your API.

## Read the task status

```toml title="requests/task-status.toml"
[input]
task = { required = true }

[send]
path = "/tasks/{{ task }}"

[output]
state = "{{ response.data.state }}"
ok = "{{ response.data.ok }}"
```

Those outputs become `poll.state` and `poll.ok` in the outer request.

## Decide when to stop

Skiff’s `[poll]` block follows `[send.body]`. The task ID comes from the initial `POST /deployments` reply.

```toml title="requests/deploy.toml" hl_lines="5 6"
[poll]
use = "./task-status"
interval = "2s"
timeout = "180s"
until = "{{ poll.state == 'finished' }}"  # (1)!
success = "{{ poll.ok }}"  # (2)!

[poll.input]
task = "{{ response.data.task }}"
```

1. Stop polling when the task finishes.
2. Check whether the finished task succeeded.

Without `success`, a finished failure reports `ok`. Set `error` in `[poll]` for a custom failure message. See [Request files](../reference/request.md) for timing, backoff, and inline poll options.

## Verify and test

```bash
klyft verify ./skiff
klyft apply ./skiff
```

Run **Deploy** against the simulated API. The deployment stays in progress while klyft checks the task. When Skiff reports `finished`, the step shows the outcome from `poll.ok`.
