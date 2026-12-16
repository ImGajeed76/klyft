---
title: The klyft command
description: Try Skiff, start a project, check and reload TOML, or manage the systemd service. Includes flags, output and exit codes.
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

  aliases: [cli, command line, demo, skiff, init, serve, verify, apply, install, uninstall, systemd, reload]

  prev: ./klyft-toml.md
  next: ../how-to/poll-a-long-operation.md
---

# The klyft command

!!! info "Where to start"
    Run `klyft demo` to try a complete dashboard. Run `klyft init dashboard` to connect your own API. If you already have a project, run `klyft serve` in the directory containing `klyft.toml`.

| Command | Purpose |
| --- | --- |
| `klyft` | Show the same help as `klyft --help`. |
| `klyft demo` | Run the bundled Skiff dashboard and simulated API. |
| `klyft init [directory]` | Create starter files for your API. |
| `klyft serve [directory]` | Start the web UI. |
| `klyft verify [directory]` | Check the configuration offline. |
| `klyft apply [directory]` | Validate the project and request a reload. |
| `klyft install` | Install the systemd service. |
| `klyft uninstall` | Remove the systemd service and installed binary. |
| `klyft version` | Print the version. |
| `klyft help [command]` | Show general help or help for one command. |

## Choosing a project

`init`, `serve`, `verify` and `apply` use the current directory by default. To work elsewhere, pass the directory once, either as an argument or with `-c` / `--config`. Put the command first. These three calls all check the same project.

```bash
klyft verify ./dashboard
klyft verify -c ./dashboard
klyft verify --config ./dashboard
```

!!! note "Existing installations"
    Only `install` defaults to `/etc/klyft`. To check that project from another directory, run `klyft verify /etc/klyft`. The installed systemd unit already passes its configuration directory explicitly.

    Existing scripts can still use `-config`, `-port`, `-dry-run` and `-and-start`.

## `klyft demo`

Starts Skiff on loopback with its own simulated API and sample data. The binary contains everything it needs. Enter any made-up username and token on Unlock. Try a deployment and choose **See results** to copy the deployment ID and the one-time demo key. Ctrl+C stops the demo and discards its data.

| Option | Meaning |
| --- | --- |
| `-p`, `--port PORT` | Choose a web port. The default is `55938`. |
| `--log-level LEVEL` | Set the [runtime log level](#runtime-logs). Defaults to `error`. |
| `--export DIR` | Write the Skiff configuration to a directory and exit without starting a server. Existing files are preserved. Use this option on its own. |

!!! steps "Edit the Skiff example"
    1. **Export the TOML.** Use a fresh directory.

       ```bash
       klyft demo --export ./skiff
       klyft verify ./skiff
       ```

       Skiff's preset deliberately includes some unsupported theme options. You can still run the example with that warning.

    2. **Run the standalone fake API.** The export contains the configuration files only. To run them, open a second terminal in a checkout of the klyft repository. With Go installed, start the simulated API on port 8500.

       ```bash
       go run ./cmd/klyft-fakeapi
       ```

    3. **Serve your copy.** In the first terminal, start klyft with the exported directory. If the bundled demo still occupies the default port, stop it or pass `-p 8080`.

       ```bash
       klyft serve ./skiff
       ```

## `klyft init`

Creates a project for your own HTTP API. It leaves existing files alone and refuses to overwrite an existing project. Generating the files makes no network calls.

```bash
klyft init dashboard
```

- **`dashboard/klyft.toml`** sets the API base URL and sidebar. Replace `https://example.invalid` with your API's base URL.
- **`dashboard/views/overview.toml`** contains a GET request and a table. Change `/services` to your endpoint. For a JSON array, keep `{{ response }}`. For an object containing a `data` array, use `{{ response.data }}`. Match the columns to fields on each object.

```bash
klyft verify dashboard
klyft serve dashboard
```

See [Your first klyft](../tutorial/overview.md) for a complete example with GitHub's public API.

## `klyft serve`

Checks the configuration and starts the server. The default address is `127.0.0.1:55938`. The [server settings](./klyft-toml.md#server) control the bind address and port. Pass `-p PORT` or `--port PORT` to override the port for this run. Valid ports range from 1 to 65535.

```bash
klyft serve ./dashboard -p 8080
```

!!! output "In an interactive terminal"
    ```text
      Open               http://127.0.0.1:8080
      Project directory  /home/alex/dashboard
      Reload             klyft apply /home/alex/dashboard

      Press Ctrl+C to stop.
    ```

Open the printed URL in a browser. To load edits, copy the reload command into a second terminal. Its absolute path also works from outside the project directory. If the server cannot register for reloads, restart it after edits.

### Runtime logs

Both `serve` and `demo` default to `--log-level error`. Startup instructions and configuration diagnostics remain visible. Runtime logs go to standard error. Each level includes the levels above it.

| Level | What it adds |
| --- | --- |
| `error` | Failed runs and form requests, rejected reloads and server errors. |
| `warn` | Warnings such as failed form expressions. |
| `info` | Routine run outcomes and successful reloads. |
| `debug` | HTTP route patterns and request durations. |

```bash
klyft serve ./dashboard --log-level info
klyft demo --log-level debug
```

When a request fails, look for the HTTP status or a cause such as `dns`, `timeout` or `unreachable`. The failure log omits upstream messages.

## `klyft verify`

Checks syntax, keys, expressions and wiring without contacting your API. Use `--verbose` to see a row for each file. A clean default check prints a single summary.

```bash
klyft verify ./dashboard
```

!!! output
    ```text
      OK  2 files checked in /home/alex/dashboard
    ```

If a key looks misspelled, klyft suggests a close match. Diagnostics include the filename and a line number when the parser provides one.

!!! output "Example diagnostic" { type=danger }
    ```text
      Error    views/overview.toml
               unknown key "widget.lable"
      Hint     Did you mean "label"?
    ```

!!! tip "Use verify in CI"
    No credentials or network access are needed. Warnings allow startup. Errors stop it.

Verification cannot tell you which fields the API will return. For example, a syntactically valid `{{ row.name }}` still depends on the actual rows. See [Wiring and scope](../concepts/wiring.md).

## `klyft apply`

Validates the chosen project and requests a reload from the server running that project. If validation fails, the running configuration stays untouched. If klyft cannot identify a single matching instance, it refuses to guess. For a server you started in a terminal, run `apply` as the same user. Both shells need access to the same runtime or temporary directory. If several servers use that project, the error lists their addresses and process IDs. Stop the extra instance before trying again.

```bash
klyft apply /home/alex/dashboard
```

!!! output
    ```text
      Reload requested for /home/alex/dashboard
    ```

The message confirms that klyft sent the request. The server checks the files again and keeps the previous configuration if that check fails. The server logs failed reloads by default. Use `--log-level info` to see successful reloads too, then refresh the page. Changes to `server.bind` or `server.port` require a restart.

## `klyft install`

Installs a systemd unit, creates a service account and copies the binary to `/usr/local/bin/klyft`. If the project directory is absent, installation creates an empty directory readable by the service group. Existing directory permissions stay unchanged.

| Option | Meaning |
| --- | --- |
| `-c`, `--config DIR` | Use this project directory. Defaults to `/etc/klyft`. |
| `--dry-run` | Print the installation plan without making changes. Works without root. |
| `--start` | Require a valid project, enable the service at boot and start it now. Also accepts `--and-start`. |

!!! steps "Install on a fresh machine"
    1. **Preview the plan.**

       ```bash
       klyft install --dry-run
       ```

    2. **Install the service.** This step requires root. The service stays stopped on a fresh install.

       ```bash
       sudo klyft install
       ```

    3. **Put your project in `/etc/klyft`.** Give the service account read access to the files and read and traversal access to project directories. It also needs traversal access to each parent directory. Files created with `sudo klyft init` may still belong to the root group. Check their group and permissions before starting. Keep the project outside home and temporary directories, which the service cannot access.

    4. **Check the project, then enable it at boot and start it now.**

       ```bash
       sudo -u klyft -g klyft /usr/local/bin/klyft verify /etc/klyft
       sudo systemctl enable --now klyft
       ```

With a project already in place, `sudo klyft install --start` checks it twice. The first check catches configuration errors before installation. After installation, klyft runs the verifier as the service account. If this fails, the unit stays installed and klyft skips the enable and start request. Correct the permissions and repeat step 4.

Use `klyft install --dry-run --start` to preview the plan. A preview validates the project as the current user only.

## `klyft uninstall`

Stops and disables the systemd service, removes `/usr/local/bin/klyft` and `/etc/systemd/system/klyft.service`, then reloads systemd. Your configuration and the service account stay in place by default. Copies in other locations, including `~/.local/bin/klyft`, stay in place too.

```bash
klyft uninstall --dry-run
sudo klyft uninstall
```

| Option | Meaning |
| --- | --- |
| `--dry-run` | Preview the steps without making changes. Works without root. |
| `--purge` | Also delete the default project and the account created by the installer. |

!!! warning "Choose whether to purge before uninstalling"
    Preview the full removal with `klyft uninstall --purge --dry-run`. If you want to delete **all contents of `/etc/klyft`**, use `sudo klyft uninstall --purge` in place of the ordinary uninstall command. Once the service unit is gone, another uninstall can report retained files and accounts but cannot delete them.

    Purge leaves custom project directories alone. It keeps the default directory if systemd reports overrides or pending changes, if klyft cannot confirm the default project, if the directory is a symbolic link, or if there is a mount at or beneath it. It also keeps pre-existing accounts and accounts from older installations whose ownership cannot be confirmed.

    If purge removes the service account while keeping a project, check the group ownership of the retained files. Some systems remove the matching group along with the account.

The preview lists planned steps. Actual removal reports each completed step and stops on the first error. If the final systemd reload fails after the unit is gone, run `sudo systemctl daemon-reload` to finish.

## `klyft help` and `klyft version`

`klyft help`, `klyft -h` and `klyft --help` show general help. For a specific command, `klyft help serve`, `klyft serve -h` and `klyft serve --help` show the same options.

`klyft version`, `klyft -v` and `klyft --version` print the version on a single line.

## Output and exit codes

Help and successful results go to standard output. Warnings go to standard error. A failed check sends the entire report to standard error, including the summary. Set `NO_COLOR=1` to disable terminal decoration.

| Code | Meaning |
| ---- | ------- |
| `0` | Success, including help and checks with warnings only. |
| `1` | Invalid configuration or an operational failure. |
| `2` | Invalid command, option or argument. |

## See also

- [klyft.toml](./klyft-toml.md) describes the project settings.
- [The evaluation model](../concepts/model.md) explains which names the checker can resolve.
