---
title: Wiring and scope
description: A unit receives only what its call site wired into it. Nothing is inherited from the surrounding scope, so an unwired name is undefined rather than quietly picked up from a caller that happened to spell it the same way.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/wiring
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 6m

  status: stable

  aliases: [wiring, scope, inputs, outputs, explicit wiring, call site, builtins, response, row]

  prev: ./model.md
  next: ./expressions.md
---

# Wiring and scope

!!! info "In one line"
    A unit gets exactly what its call site handed it, by name, and nothing else.

Every unit declares what it needs. Every call site says where those values come from. There is no third route by which a value can arrive.

## Two halves of one interface

A unit declares its inputs:

```toml title="requests/rollback.toml"
[input]
deployment = { required = true }
service = { required = true }

[send]
method = "POST"
path = "/deployments/{{ deployment }}/rollback"
```

A call site maps its own names onto those:

```toml title="views/deployments.toml"
[[request]]
use = "rollback"

[request.input]
deployment = "{{ row.id }}"        # (1)!
service = "{{ chosen_service }}"   # (2)!
```

1. The left side is the request's name for it. The right side is an expression in the caller's scope.
2. The request never learns that this caller had a `row` at all, or a `chosen_service`.

That is what makes one request file usable from a form, a view, a klyft's submit and another request's polling loop without editing it.

## Standalone files have their own scope

This is the part that surprises people, so here it is plainly.

!!! danger "A matching name is not a connection"
    A form receives only what its step wired in `[step.input]`. It does **not** receive what an earlier step collected, even when the names match exactly. A request receives only its declared inputs. An unwired name is undefined, not inherited.

```toml title="klyfts/deploy.toml" hl_lines="9 10"
[[step]]
form = "pick-project"       # collects a value called `project`

[[step]]
form = "pick-environment"   # declares an input called `project`

# Without this block, `project` is undefined inside pick-environment,
# even though the step above collected exactly that name.
[step.input]
project = "{{ project }}"
```

Leave it out and klyft refuses to load:

!!! output "klyft verify" { type=danger }
    ```text
      Error    klyfts/deploy.toml
               step does not supply required input "project"
                 forms/pick-environment.toml takes:  project (required)
      Hint     "project" is in scope here. Wire it with: project = "{{ project }}"
    ```

The reason is portability. A unit's `[input]` block is the complete list of what it needs. You can read one file and know what it requires, move it into another klyft, and it will either wire up or fail at load. If scopes leaked, a form would work in one place and break in another for reasons visible in neither file.

## What a unit hands back

Outputs are the same idea in reverse. A unit names what it produces; everything else stays local.

=== "A request"
    ```toml title="requests/list-projects.toml"
    [output]
    projects = "{{ map(response.data, .id) }}"
    ```

    Only `projects` enters the caller's state. The raw response does not, and nor does anything else evaluated on the way.

=== "A form"
    ```toml title="forms/pick-environment.toml"
    [output]
    project = "{{ project }}"
    environment = "{{ environment }}"
    ```

    A form's controls are local to it. The klyft sees only what `[output]` names, so a scratch field used to filter a dropdown never leaks upward.

## Inputs and shorthands

Declare each input under `[input]`. The caller supplies a value, otherwise `env` reads an environment variable and `default` supplies a fallback. Defaults can read earlier inputs in declaration order. Put fixed data in `[constants]`.

For a required input, verification checks that there is a source. During collection a request can wait for a choice. A missing required value at submission is an error.

```toml
[[submit]]
use = "./deploy"
pass = ["project", "environment"]

[submit.input]
version = "{{ commit }}"
```

`pass` forwards the named inputs unchanged. A form can likewise put `export = ["project"]` before its first table to return a name unchanged. A repeated name or an overlap with the corresponding `input` or `output` table fails verification.

!!! note "When to make a file"
    An inline request or inline step reads the surrounding scope at that position. Move it to a file when it needs its own declared interface.

## Names klyft supplies

A few names come from klyft rather than from your config. Each is available only where it means something, which is why they are not in scope everywhere.

| Name | Available in | What it holds |
| ------------ | ------------------------------------------------------------ | ------------- |
| `response`   | A request's `[output]`, `[meta]`, `success`, `error`, and its whole poll block | The parsed body of the call that just ran. |
| `http_status` | The same places as `response`                                | That call's HTTP status. Beside the body, never inside it. |
| `poll` | Poll conditions, final outputs and metadata of a polling request | Latest attempt, including `response`, `http_status` and any declared outputs. |
| `row`        | A column's `value`, `tone` and `disabled`, a column button's `confirm` and `input`, a `row_name`, a `bar`'s and a `sparkline`'s `value`, and a `bar`'s `tone` | The current item of a source. |
| `index`      | The same places as `row`                                     | The current item's position. |
| `credential` | A request's `path`, `[send.header]`, `[send.query]` and `[send.body]`, and a credential's own `value` | The configured credentials, by name. |

A column's `visible` is the one column expression `row` is not in. It is answered once for the whole table, before any row exists, because a header with cells under only some rows would not line up. klyft refuses a `row` there at load.

Using one outside its place is a load-time error, not an empty value.

In a per-item expression, `row.name` reads a field of the current item and `name` reads the surrounding scope. Verification catches a misspelled root variable even inside a column. The fields returned by a remote API can only be checked when data arrives.

Use `option` inside `option_key`, `option_label` and `option_disabled`. Use `global` anywhere a file reads [shared constants](../reference/klyft-toml.md#constants).

## See also

- [The evaluation model](./model.md), for why order decides what is in scope at all.
- [Request files](../reference/request.md), for the full `[input]` and `[output]` reference.
- [Credentials](./credentials.md), for the one builtin with security consequences.
