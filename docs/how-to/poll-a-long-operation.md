---
title: Poll a long-running operation
description: When an API answers immediately with a job id and does the work afterwards, a poll block waits for it. Two conditions decide when it is over and whether it worked.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/poll-a-long-operation
  type: how-to

  applies_to:
    - klyft
    - async-api

  language: en
  difficulty: intermediate
  time_estimate: 8m

  status: stable

  aliases: [poll, polling, async, long running, task id, job id, wait for completion]

  prev: ../reference/cli.md
---

# Poll a long-running operation

!!! info "In one line"
    Add `[send.poll]` naming a second request to check with, `until` for when it is over, and `success` for whether it worked.

Plenty of APIs answer a write immediately with a task id and do the actual work afterwards. Without help, klyft would report such a request as finished the moment the id came back, which is true and useless: the reboot has not happened yet.

```mermaid
sequenceDiagram
    participant K as klyft
    participant A as your API
    K->>A: POST /reboot
    A-->>K: 200, task id
    loop every `interval`, until `until` is true
        K->>A: GET /tasks/{id}/status
        A-->>K: status
    end
    Note over K: `success` decides ok or failed
```

## What you need

An endpoint that starts the work and returns some handle, and an endpoint that reports on that handle. If your API has no task concept, you do not need any of this.

## Do it

!!! steps
    1. **Write the request that checks on the operation.**

       It is an ordinary request. Nothing marks it as a polling request, which is why the same file can also be used directly if you want a "check this task" button.

       ```toml title="requests/task-status.toml"
       [input]
       node = { required = true }
       upid = { required = true }

       [send]
       path = "/nodes/{{ node }}/tasks/{{ upid }}/status"

       [output]
       status = "{{ response.data.status }}"
       exitstatus = "{{ response.data.exitstatus }}"
       ```

    2. **Add a poll block to the request that starts the work.**

       ```toml title="requests/reboot-guest.toml" hl_lines="9 12 13"
       [input]
       node = { required = true }
       vmid = { required = true }

       [send]
       method = "POST"
       path = "/nodes/{{ node }}/qemu/{{ vmid }}/status/reboot"

       [send.poll]
       use = "task-status"
       interval = "2s"
       until = "{{ poll.status == 'stopped' }}"
       success = "{{ poll.exitstatus == 'OK' }}"
       ```

    3. **Wire the checking request's inputs.**

       This is the part that makes one mechanism cover every async API. The outer request's `response` is in scope here, so the id it just handed back becomes the id you poll with.

       ```toml title="requests/reboot-guest.toml"
       [send.poll.input]
       node = "{{ node }}"           # (1)!
       upid = "{{ response.data }}"  # (2)!
       ```

       1. The outer request's own inputs are in scope, so you do not have to re-derive the node.
       2. `response` is the reply to the `POST`. For this API that is the task id itself.

    4. **Name the run, so the panel says what is happening.**

       ```toml title="requests/reboot-guest.toml"
       [meta]
       title = "Reboot guest {{ vmid }}"
       task = "{{ response.data }}"
       ```

       The title is built from inputs alone, so it appears while the operation is still running rather than after it. See [Runs](../concepts/runs.md#naming-a-run).

    5. **Check it.**

       ```bash
       klyft verify -config .
       ```

       `verify` confirms that `use` names a request that exists and that every input it declares is wired.

## The two conditions

They answer different questions, and conflating them is the mistake worth avoiding.

| Condition | Question | If you get it wrong |
| --------- | -------- | ------------------- |
| `until` | Is the operation over? | Too narrow and klyft waits until it times out on a task that finished long ago. |
| `success` | Did it work? | Omit it and a task that ended in failure is reported as `ok`. |

!!! danger "A finished operation is not a successful one"
    A task that ran to completion with a bad exit status satisfies `until` and fails `success`. That is exactly the case worth separating: the work is over, and it did not do what you asked. If you only write `until`, klyft has no way to tell those apart and will call it `ok`.

Add `error` to control the message shown when `success` is false:

```toml
[send.poll]
error = "{{ poll.exitstatus }}"
```

## Timing

| Field | Default | Bounds |
| ---------- | ------- | ------ |
| `interval` | 2s | The wait between polls. |
| `timeout` | 5m | The whole wait. |

!!! warning "Timing out does not cancel anything"
    Reaching the poll timeout means klyft stopped waiting. It does not, and cannot, stop the operation: an API that accepted the job has the job. The run panel reports `timed out` and says the operation may still be running upstream, which is the honest reading.

    Set `timeout` from how long the operation actually takes at its worst, not from how long you are willing to watch it.

!!! tip "Do not poll faster than the answer changes"
    `interval` is your load on the upstream, multiplied by everyone watching. A reboot that takes thirty seconds does not need a check every 200ms. klyft raises anything under a millisecond to one, and reads `"0s"` as saying nothing at all, so that polls at the two-second default. The sensible value is yours to pick.

## Troubleshooting

!!! accordion
    - **Every run reports `timed out`, but the operation clearly finished**

      `until` never became true. Check the value your status endpoint actually returns, including its case and type: `"stopped"` is not `"Stopped"`, and a status returned as a number will never equal a string.

      Add the field to `[meta]` temporarily and open a run to see exactly what came back.

    - **Runs report `ok` even when the operation failed**

      You have `until` but no `success`. klyft stopped waiting and had no condition telling it whether the result was good, so it took the request's own HTTP status, which was fine, because starting the job did succeed.

    - **`poll` is undefined in my expression**

      `poll` exists only inside `until`, `success` and `error`. In `[send.poll.input]` you are wiring *before* the first poll, so what is in scope there is the outer request's `response` and its inputs.

    - **The poll fires but the id is wrong**

      `response` in `[send.poll.input]` is the reply to the outer request. If your API wraps the id, reach into it: `{{ response.data.upid }}` rather than `{{ response.data }}`.

## See also

- [Request files](../reference/request.md#sendpoll), for every field on a poll block.
- [Runs and the run panel](../concepts/runs.md), for what the five outcomes mean.
