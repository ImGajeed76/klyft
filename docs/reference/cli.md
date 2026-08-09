---
title: The klyft command
description: "Six commands: serve, verify, apply, install, debug and version. What each does, the flags it takes, and what it prints."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/cli
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 8m

  status: stable

  aliases: [cli, command line, serve, verify, apply, install, debug, systemd, reload]

  prev: ./klyft-toml.md
  next: ../how-to/poll-a-long-operation.md
---

# The klyft command

!!! info "In one line"
    `klyft` serves, `klyft verify` checks a config without running it, and `klyft apply` reloads a running instance only if the new config is valid.

!!! output "klyft help"
    ```text

          __   __      ______
         / /__/ /_  __/ __/ /_
        / //_/ / / / / /_/ __/
       / ,< / / /_/ / __/ /_
      /_/|_/_/\__, /_/  \__/
             /____/

      klyft renders a web UI from TOML configuration files.

        klyft, klyft serve    run the server
        klyft verify          check the config and report problems
        klyft apply           check, then reload the running server
        klyft install         install the systemd service
        klyft debug           run on its own port, refusing writes
        klyft version         print the version

        -config <dir>         config directory (default /etc/klyft)
    ```

Every command except `version` takes `-config <dir>`, defaulting to `/etc/klyft`. `klyft help` prints the same summary as above.

## `klyft serve`

Runs the server. Bare `klyft` does the same thing, because that is what people type.

| Flag | Meaning |
| --------- | ------- |
| `-config` | The config directory. Default `/etc/klyft`. |
| `-port` | Override the configured port. |

```bash
klyft serve -config ./examples/skiff -port 55939
```

## `klyft verify`

Loads and validates the config, then exits nonzero if anything is an error. It runs no requests and touches nothing.

```bash
klyft verify -config /etc/klyft
```

!!! output
    ```text
      klyft verify  /etc/klyft

      klyft.toml                                              ! 1 warning
      forms/pick-environment.toml                             ✓ ok
      klyfts/deploy.toml                                      ✓ ok
      requests/list-deployments.toml                          ✓ ok
      views/deployments.toml                                  ✓ ok

      ! klyft.toml
        the preset asks for font, font_heading, chart_color, which klyft does not have; the rest of it applies

      5 files, 0 errors, 1 warning
    ```

Because klyft can compute the exact scope at every block without running anything, `verify` catches wiring mistakes rather than only syntax: a name nothing declares, a step that leaves an input unwired, a widget span outside 1 to 12, a destructive action with no confirmation.

It also refuses a key it does not recognise, anywhere in any file, and suggests the nearest one it does, when there is one close enough:

!!! output { type=danger }
    ```text
      ✗ requests/deploy.toml
        unknown key "send.mehtod"

        → Did you mean "method"?
    ```

    A key klyft ignored would be a line in the file that does nothing, which is the failure this whole design exists to prevent.

The exceptions are the expressions evaluated per row: a column's `value`, `tone`, `disabled`, `confirm` and `input` wiring, any `row_name`, a `bar`'s and a `sparkline`'s `value`, and a `bar`'s `tone`. In each of those the names come from a row klyft has not fetched, so it checks them for syntax and no more. A column's `visible` is checked in full, since it is answered before any row exists, and so is a button column's own wiring. See [Wiring and scope](../concepts/wiring.md).

!!! tip "Put it in CI"
    `verify` needs no network and no credentials. It is the cheapest possible guard against a config that would fail to start at three in the morning.

Errors stop a config loading. Warnings do not, and name things that are legal but usually mistakes, such as a write request wired to run on view load. That one is also skipped when the view draws: a view runs only requests whose own method is a read.

## `klyft apply`

Validates, then signals the running process to reload. If validation fails, nothing is signalled and the running config is untouched:

!!! output "A config with an error" { type=danger }
    ```text
      klyft apply  /etc/klyft


      ✗ views/dashboard.toml
        widget stat value reads "deployments", which is not in scope here

          Nothing is in scope at this point.

      5 files, 1 error

      Not applying: the running config is untouched.
    ```

!!! note "Diagnostics name a file, not a line"
    Only an error raised while the TOML is being read carries a line number: a syntax error, or a value klyft refuses as it decodes it, such as a zero duration. An expression that never closes carries one in a field decoded as a value, like `help` or `default`, and not in a field held as an expression, like `path` or `visible`, which is compiled after the file is read. Everything else, wiring and scope included, is found after the file has parsed, where the position of a block is no longer the useful thing to point at.

That ordering is the point: a bad edit cannot take down a working instance. Reloading is a SIGHUP, which is also what `systemctl reload klyft` sends, so the two do exactly the same thing.

## `klyft install`

Installs the systemd service. Every step is idempotent, so running it twice is safe and re-running after a partial failure finishes the job rather than compounding it.

!!! steps "What it does"
    1. Creates a system account for the service to run as, with no login shell and no home. klyft needs an identity to drop privileges to, not a user anyone signs in as.

    2. Creates the config directory if it is absent, owned by root and readable by the service group. klyft reads its config and never writes it. It is left empty; klyft writes no starter config.

        A directory that already exists is left exactly as it is, permissions included. If klyft cannot read it, the service will not start.

    3. Copies this executable into place, written beside the target and renamed, because a partial copy over a running binary is how a service comes back broken.

    4. Writes a hardened systemd unit with `ExecReload` wired to SIGHUP.

    5. Runs `daemon-reload`, then either starts the service or prints the commands for you to do it.

| Flag | Meaning |
| ------------ | ------- |
| `-and-start` | Start the service after installing. |
| `-dry-run` | Print the plan and stop. |

```bash
sudo klyft install -dry-run
```

!!! warning "It needs root"
    Creating a user and writing into `/etc` and the unit directory require privileges. Without them the install stops before changing anything.

## `klyft debug`

Runs a second instance on its own port, so a debug instance can never be mistaken for the real one.

| Flag | Meaning |
| --------------- | ------- |
| `-allow-write` | Permit write requests. |
| `-port` | Override the debug port. |

**Write requests are refused by default.** For an action, anything that is not a `GET`, `HEAD` or `OPTIONS` is rejected. A klyft submit is refused whatever its requests are, since submit is the write path by definition:

!!! output { type=warning }
    ```text
    debug mode refuses write requests; restart with --allow-write to permit them
    ```

That makes it safe to point a debug instance at a real upstream to inspect what a view renders, without a stray click doing something to production.

## `klyft version`

Prints the version and exits.

## Exit codes

| Code | Meaning |
| ---- | ------- |
| `0` | Success. For `verify`, no errors. |
| `1` | The config has errors, or the command failed. |
| `2` | The command line itself was wrong: an unknown command or a bad flag. |

## See also

- [klyft.toml](./klyft-toml.md), for the port and everything else `serve` reads.
- [The evaluation model](../concepts/model.md), which is what `verify` is checking.
