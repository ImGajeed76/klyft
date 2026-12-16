---
title: The klyft command
description: Find the command, directory, flags and exit code for each klyft operation.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/reference/cli
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner

  status: stable

  aliases: [cli, command line, demo, skiff, init, serve, verify, apply, install, uninstall, systemd, reload]
  prev: ../concepts/runs.md
  next: ./klyft-toml.md
---

# The klyft command

```text
klyft <command> [directory] [options]
```

| Command | Purpose |
| --- | --- |
| `klyft` | Show general help (same as `--help`). |
| [`klyft demo [directory] [options]`](#klyft-demo) | Try Skiff, run an edited copy, start its API or export the files. |
| [`klyft init [directory] [options]`](#klyft-init) | Create starter `klyft.toml` and `views/overview.toml`. |
| [`klyft serve [directory] [options]`](#klyft-serve) | Validate a project and start the web UI. |
| [`klyft verify [directory] [options]`](#klyft-verify) | Validate TOML syntax, keys, expressions, and wiring offline. |
| [`klyft apply [directory] [options]`](#klyft-apply) | Validate a project and reload its running server. |
| [`klyft install [options]`](#klyft-install) | Install the systemd unit, service account, and `/usr/local/bin/klyft`. |
| [`klyft uninstall [options]`](#klyft-uninstall) | Remove the systemd unit and `/usr/local/bin/klyft`. |
| [`klyft version`](#klyft-help-and-klyft-version) | Print the binary version. |
| [`klyft help [command]`](#klyft-help-and-klyft-version) | Show general or command help. |

## Project directory

`init`, `serve`, `verify` and `apply` use the current directory unless you pass a path or `-c DIR` (`--config DIR`). Specify the directory once, before or after the options. Use `--` to end option parsing or prefix a directory starting with a hyphen with `./`.

```bash
klyft verify ./dashboard
klyft apply ./dashboard
```

`install` uses `/etc/klyft` by default and accepts a directory only via `-c` or `--config`. To reload that service, specify the project explicitly with `sudo klyft apply /etc/klyft`.

## `klyft demo`

```text
klyft demo [directory] [options]
```

Without a directory, klyft runs the bundled Skiff project. Pass an [edited copy](../tutorial/overview.md) to use your files with the same simulator. Both modes listen on `127.0.0.1` and reset simulated data on exit.

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | bundled Skiff | Use this directory instead of a positional path. |
| `--api-only` | off | Run only the simulated API at `http://127.0.0.1:8500/v1`. Omit the directory. |
| `-p`, `--port PORT` | `server.port` or `55938` | Override the web port, or the API port with `--api-only` (default `8500`). |
| `--log-level LEVEL` | `error` | Log level (`error`, `warn`, `info`, `debug`). |
| `--export DIR` | none | Write Skiff TOML files and exit. Use this option alone. |
| `-h`, `--help` | | Command help. |

`demo DIR` uses a private simulator in place of `api.base_url` and refuses requests to other hosts. `klyft apply DIR` reloads the files while the simulator keeps running. Use `klyft serve DIR` to contact the configured API.

`--export` refuses symlinks, existing `.toml` files, and reserved unit directories (`requests`, `forms`, `klyfts`, `views`).

## `klyft init`

```text
klyft init [directory] [options]
```

Creates `klyft.toml` and `views/overview.toml` offline. Refuses symlinks, existing `.toml` files, and reserved unit directories (`requests`, `forms`, `klyfts`, `views`).

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | `.` | Target directory. |
| `-h`, `--help` | | Command help. |

See [Connect an API](../how-to/connect/connect-api.md).

## `klyft serve`

```text
klyft serve [directory] [options]
```

Validates and starts the server on `server.bind` (`127.0.0.1`) and `server.port` (`55938`) from [klyft.toml](./klyft-toml.md). Registers for `klyft apply`, reloads on `SIGHUP`, and shuts down gracefully on `SIGINT`/`SIGTERM` (`5s` timeout).

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | `.` | Project directory. |
| `-p`, `--port PORT` | `server.port` or `55938` | Override listening port (`1` to `65535`). |
| `--log-level LEVEL` | `error` | Log level (`error`, `warn`, `info`, `debug`). |
| `-h`, `--help` | | Command help. |

### Runtime log levels

`serve` and `demo` write cumulative structured text logs to `stderr`. Startup info and config diagnostics still print at `error`.

| Level | Included events |
| --- | --- |
| `error` | Failed runs and form requests, rejected reloads, server errors. |
| `warn` | Non-fatal runtime warnings (such as failed form expressions). |
| `info` | Routine run outcomes and successful reloads. |
| `debug` | HTTP route patterns and request durations. |

Failed requests log the HTTP status or transport cause (`timeout`, `cancelled`, `dns`, `tls`, `unreachable`, `transport`, `request`) and omit upstream response bodies.

## `klyft verify`

```text
klyft verify [directory] [options]
```

Checks TOML syntax, keys, expressions, and wiring offline (no API calls or credentials). Warnings allow startup (exit `0`). Errors block startup (exit `1`).

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | `.` | Project directory. |
| `--verbose` | `false` | Print one status row (`OK`, `Warning`, `Error`) per checked file. |
| `-h`, `--help` | | Command help. |

`-v` is rejected with a hint to use `--verbose`. Offline checks cannot verify runtime API response shapes.

## `klyft apply`

```text
klyft apply [directory] [options]
```

Validates offline, then sends `SIGHUP` to the running server for that directory. Failed checks leave the running config untouched.

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | `.` | Project directory. |
| `-h`, `--help` | | Command help. |

For terminal-started servers, run `apply` as the same user with the same runtime or temp directory. If multiple servers match, `apply` lists their addresses and PIDs and refuses to guess.

`Reload requested` confirms the signal was sent. The server validates the project again and keeps the old configuration if it fails. `server.bind` and `server.port` changes require a restart.

## `klyft install`

```text
klyft install [options]
```

Creates the `klyft` system user (`/usr/sbin/nologin`, no home) and project directory (`0750`, group `klyft`, preserving existing permissions) if absent, atomically copies itself to `/usr/local/bin/klyft`, writes `/etc/systemd/system/klyft.service`, and runs `systemctl daemon-reload`. Needs root except with `--dry-run`.

| Option | Default | Meaning |
| --- | --- | --- |
| `-c`, `--config DIR` | `/etc/klyft` | Config directory written into the unit. |
| `--dry-run` | `false` | Print plan without changes (no root needed). |
| `--start` | `false` | Validate before install, re-verify as `klyft` after, then `systemctl enable --now klyft.service`. Alias `--and-start`. |
| `-h`, `--help` | | Command help. |

`ProtectHome=yes` and `PrivateTmp=yes` disallow paths under `/home`, `/root`, `/run/user`, `/var/home`, `/tmp`, and `/var/tmp`.

If `--start` fails post-install checks as `klyft`, the unit stays installed and stopped. `--dry-run --start` checks as the current user only. See [Run as a systemd service](../how-to/run/systemd.md).

## `klyft uninstall`

```text
klyft uninstall [options]
```

Runs `systemctl disable --now klyft.service`, deletes `/usr/local/bin/klyft` and `/etc/systemd/system/klyft.service`, and runs `systemctl daemon-reload`. Keeps the project directory, `klyft` account, and other binary copies by default. Needs root except with `--dry-run`.

| Option | Default | Meaning |
| --- | --- | --- |
| `--dry-run` | `false` | Print removals and kept items without changes (no root needed). |
| `--purge` | `false` | Also remove the installer-created `klyft` account (`userdel`) and `/etc/klyft` when eligible. |
| `-h`, `--help` | | Command help. |

!!! warning "Purge can permanently delete project files"
    Check [known issues](../how-to/run/known-issues.md) before using `--purge`. A path containing unusual whitespace can cause klyft to delete the wrong directory. Plain `klyft uninstall` keeps your files.

    Purge requires the installed unit file. It cannot run after removal. If the installer-created group disappears, check the group ownership of retained files.

Removal stops on the first error. If `systemctl daemon-reload` fails after unit removal, run `sudo systemctl daemon-reload`.

## `klyft help` and `klyft version`

`klyft`, `klyft help`, `-h`, and `--help` print general usage. `klyft help <command>` and `klyft <command> -h`/`--help` print one command's options.

`klyft version`, `-v`, and `--version` print `klyft <version>`.

## Output and exit codes

Help, version, and normal output write to `stdout`. Errors, warnings, logs, and full failing `verify` reports (including summary) go to `stderr`.

ANSI color turns off outside interactive terminals, with non-empty `NO_COLOR`, or with `TERM=dumb`.

| Exit code | Meaning |
| --- | --- |
| `0` | Success, help, version, dry runs, or warning-only checks. |
| `1` | Config error or operational failure. |
| `2` | Invalid command, option, or argument. |
