---
title: Runs and the run panel
description: "What happens after you press a button: the five outcomes klyft distinguishes, how it waits for an operation that outlives its response, and why a run is remembered by your browser rather than by the server."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/runs
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 6m

  status: stable

  aliases: [runs, run panel, outcomes, polling, async, task panel, history]

  prev: ./credentials.md
  next: ../reference/request.md
---

# Runs and the run panel

!!! info "In one line"
    A run is one execution of a request or a klyft's submit, tracked from the moment it starts, with an outcome that says which of five things happened.

Pressing a button in klyft starts a run. The run panel along the bottom of the window lists them, newest first, with a badge for the outcome and a timer for anything still going.

## Two kinds of row

A run is either one request or a whole klyft, and the panel treats them differently because they are different things.

=== "A request"
    Fired by a button in a view. Opening it shows what its `[meta]` block recorded: the pairs the config named, and the outcome's message if there was one.

=== "A klyft"
    Started by submitting. Opening it lists the requests the klyft ran, is running, and has still to run, each with its own outcome and timing. Opening one of *those* shows that request's metadata.

A klyft's row is marked with a stacked icon and opens in place; a request's row opens a dialog. Choose **Results** beside the runtime to open the klyft’s [result screen](../reference/klyft.md#the-result-screen). A `[meta]` holding only a `title` has no result screen.

## Five outcomes, not two

"Worked" and "did not work" is not enough to act on. klyft distinguishes five, because the right response to each is different.

| Outcome | What it means | What you do about it |
| --------- | ------------- | -------------------- |
| `ok` | The request ran and succeeded. | Nothing. |
| `failed` | It ran, and the answer was no. | Read the upstream's message. This is the API refusing, not klyft breaking. |
| `error` | The request could not be made or the response could not be understood. | Check connectivity, the base URL, TLS. Nothing reached the API, or nothing came back that klyft could parse. |
| `timed out` | klyft stopped waiting. | Check upstream. See the warning below. |
| `skipped` | Explicitly disabled, or a collection request waiting for a required input. | Check the condition and the supplied values. |
| `partial failure` | A submit chain includes successful and failed calls. | Inspect each step before deciding whether to run it again. |

!!! warning "Timed out never means cancelled"
    When klyft stops waiting, it stops *waiting*. It does not cancel anything, and it cannot: an HTTP API that accepted a job has the job. The operation is very likely still running upstream, which is why the outcome is worded the way it is and why the panel says so rather than reporting a failure.

The split between `failed` and `error` is the one worth internalising. A 500 from the API is `failed`: klyft asked, and the answer was no. A DNS failure is `error`: klyft never got to ask. Confusing the two sends you debugging the wrong system.

!!! note "`lost` is not a sixth one"
    The panel has one more badge, and it is not an outcome: it is klyft saying it does not have one. Your browser remembers starting a run the server no longer holds, so whether it finished is unknown. A restart does this, and so does a run outliving the fifteen minutes below.

## Waiting for slow operations

Many APIs answer immediately with a task id and do the work afterwards. A request handles that with a [poll block](../reference/request.md#sendpoll), which names another request to check with and the condition that means "finished".

```mermaid
sequenceDiagram
    participant K as klyft
    participant A as upstream API
    K->>A: POST /deployments
    A-->>K: 200, task id
    loop until `until` is true, or timeout
        K->>A: GET /tasks/{id}
        A-->>K: status
    end
    K->>K: is `success` true?
```

Two conditions, because they answer different questions:

- **`until`** decides when to stop polling. The operation is over.
- **`success`** decides whether it worked. A task that finished with a bad exit status is finished *and* failed.

An API with no task concept needs no poll block at all.

## Naming a run

Without help, a run is labelled with the request's id, which says what you called the file rather than what it did. A [`[meta]` block](../reference/request.md#meta) fixes that:

```toml title="requests/deploy.toml"
[meta]
title = "Deploy {{ version }} to {{ environment }}"
Project = "{{ project }}"
Service = "{{ service }}"
Task = "{{ response.data.task }}"
```

`title` labels the row. Every other key shows as a detail when the run is opened. Any key is allowed, because klyft cannot know what is worth recording about your API.

!!! tip "A title appears before the run finishes"
    Meta is rendered twice: once from the request's inputs before anything is sent, and again with the response in scope. A title built only from inputs is therefore on screen while the operation is still running, not after it. Pairs that read `response` fill in when they can.

Failed runs are described too. The run you most want named is usually the one that went wrong.

A klyft declares the same block for itself, and gets a [result screen](../reference/klyft.md#the-result-screen) out of it rather than a dialog. It describes itself rather than borrowing from the requests it ran, because it ran several and each brought a `[meta]` block of its own.

## Where a run lives

!!! cards { cols=2 }
    - **The server remembers briefly**{ type=note icon=server }
      In memory only, never on disk. A finished run is dropped once it is over 15 minutes old and another run starts, and a restart forgets everything.

    - **Your browser keeps the history**{ type=note icon=history }
      The panel's list lives in your own browser, so the durable record is yours and klyft still has no database. It holds the most recent hundred; older rows fall off the end.

Two ways to clear it, because wanting one is not wanting the other. The **trash button** in the panel header drops the list and nothing else. **Forget** drops it along with your credentials, since a locked instance should not still be showing what the last person did, and it only appears on an instance that asked you for credentials at all: where those come from the environment, the trash button is the only one.

A run ID contains 128 random bits. Anyone with the result link can read the ordinary result rows. Treat the link as private.

[One-time outputs](../reference/klyft.md#copying-public-and-one-time-results) also require an HttpOnly cookie from the submitting browser. The server keeps unclaimed values separately in memory for up to 15 minutes after completion. They stay out of the browser's run history.

A consequence worth knowing: closing the tab mid-flight loses what the browser had not yet recorded, and a server restart makes an in-flight run unrecoverable. klyft marks such a run as lost rather than leaving it spinning forever.

!!! note "What is stored"
    The panel keeps metadata: which request, the outcome, timings, and whatever `[meta]` named. It keeps no inputs.

    It does keep the message, and a failed request that declares no [`error`](../reference/request.md#error) has the response body for a message, shortened to fit. Known credentials are redacted first; nothing else is, because nothing in a config says which part of a body is sensitive. So `error` decides what a reader sees and what this browser stores, which is one more reason to write it.

## See also

- [Request files](../reference/request.md), for `[poll]` and `[meta]` in full.
- [Polling a long operation](../how-to/poll-a-long-operation.md), the task version of this page.
