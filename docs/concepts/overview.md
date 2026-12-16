---
title: What klyft is
description: klyft is one Go binary that renders a web UI from TOML files. You point it at an HTTP API, describe that API in config, and get forms and dashboards for it without writing code.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/overview
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 4m

  status: stable

  aliases: [klyft, what is klyft, overview, introduction, self-hosted api ui]

  prev: ../tutorial/overview.md
  next: ./model.md
---

# What klyft is

!!! info "In one line"
    klyft is a single binary that turns TOML files into a working web UI for an HTTP API it knows nothing about.

Plenty of services have an API and no interface worth using. The usual answer is to write a small web app: a server, a template, a form, some fetch calls, then authentication, then a deployment. That app is mostly wiring, it only ever serves one API, and it becomes a thing to maintain.

klyft is the wiring, already written. You describe the API in TOML and get an interface for it. There is no code to write and no framework to learn, and adding something to the interface means adding a file.

![A klyft dashboard listing deployments, with counts above and per-row actions](../images/deployments-light.png){ .light-only }
![A klyft dashboard listing deployments, with counts above and per-row actions](../images/deployments-dark.png){ .dark-only }

Run [`klyft demo`](../reference/cli.md#klyft-demo) to try this page against Skiff, the simulated API included in the binary. Use `klyft demo --export ./skiff` to read the TOML behind the counts, columns, badge colours and both buttons.

## The config is the product

klyft ships with no integrations. It does not know what your hypervisor is, or Grafana, or your internal billing service. It knows HTTP, and it knows how to read four kinds of file.

That constraint is what the rest of the design hangs off. klyft will not guess that a button tears down a server, that a field holds a hostname, or that a request is dangerous. Anything with meaning attached lives in your config, where you can read it.

!!! tip "The test for a klyft feature"
    If a default would only make sense for one particular API, it does not belong in klyft. An icon, a button style, a validation pattern: those are things the config author knows and klyft cannot.

The payoff is that a klyft config is worth reading. It is the whole truth about what the interface does, and there is no second place to look.

## Four kinds of file

Each kind declares its own interface: what it needs, and what it hands back.

!!! cards { cols=2 }
    - [request](../reference/request.md){ icon=arrow-left-right }
      One HTTP call. Declares its inputs, says what to send, and names the values it produces from the response.

    - [form](../reference/form.md){ icon=text-cursor-input }
      Collects input. Interleaves controls and requests, so a dropdown can be filled by a call that depends on the field above it.

    - [klyft](../reference/klyft.md){ icon=list-checks }
      A task that changes something: steps, then a submit. Writes happen in submit and nowhere else.

    - [view](../reference/view.md){ icon=layout-dashboard }
      Displays things. Interleaves requests and widgets, and never changes anything on its own.

A request is reusable across all of them. The same file can serve a form, a view, a klyft's submit and another request's polling loop, because call sites adapt to the request rather than the other way round.

## What a config looks like

Keep one `klyft.toml` at the root. A directory called `requests`, `forms`, `klyfts` or `views` contains definition files directly. Put other directories **above** these to group related files in a namespace.

```text { .tree }
config/
├── klyft.toml
├── requests/
│   └── list.toml
└── deploy/
    ├── requests/
    │   └── list.toml
    └── views/
        └── dashboard.toml
```

!!! tip "Moving a namespace"
    In `deploy/views/dashboard.toml`, `use = "./list"` selects `deploy/requests/list.toml`. The link still works if you rename `deploy`. Use `"list"` for the root request or `"deploy/list"` to name the namespaced one from another file. Missing targets fail verification. Each kind has its own set of IDs.

## What klyft does not do

!!! cards { cols=2 }
    - **No database**{ type=note icon=database }
      The upstream API is the source of truth. klyft keeps run results in memory.

    - **No background jobs**{ type=note icon=timer }
      The only recurring work is polling an operation still in flight and refreshing a view that asked for it. Both stop on their own.

    - **No client-side logic**{ type=note icon=server }
      Every expression is evaluated on the server. The browser posts a change and swaps in the HTML that comes back.

    - **No opinions about your API**{ type=note icon=unplug }
      No built-in integrations, no guessing what an endpoint means.

!!! warning "klyft does not authorize anything"
    klyft enforces nothing the API does not already enforce. If a token cannot delete a machine, the button is still drawn and the API still refuses, in its own words. Hiding a control is presentation, never protection. See [Credentials](./credentials.md).

## How klyft was built

The idea and the architecture are Oliver's: what klyft is for, the four file kinds, strict top to bottom, and the rule that nothing is implicit.

The code was written by Claude Opus 5, against tests, and reviewed as it went by Oliver and by other agents. This page says so because it is true and worth knowing, not as a caveat.

klyft is also software he runs himself, which is the part that matters for anyone deciding whether to use it: what breaks gets fixed, and what is missing gets added.

## Where to go next

!!! cards { cols=2 }
    - [The evaluation model](./model.md){ icon=arrow-down-narrow-wide }
      How blocks execute and where state comes from. The one concept worth reading before you write anything.

    - [Your first klyft](../tutorial/overview.md){ icon=rocket }
      An empty directory to a working view and form.

    - [Wiring and scope](./wiring.md){ icon=cable }
      How a value crosses from one unit into another, and why nothing is inherited.

    - [Request files](../reference/request.md){ icon=book-open }
      The reference for the kind you will write most.
