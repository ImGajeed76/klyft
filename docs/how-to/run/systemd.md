---
title: Run klyft with systemd
description: Check that the service account can read your project, then start klyft at boot on Linux.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/systemd
  type: how-to

  applies_to:
    - klyft
    - linux
    - systemd

  language: en
  difficulty: intermediate
  time_estimate: 6m

  status: stable

  aliases: [systemd, service, install, uninstall, linux, daemon]
  prev: ../theme.md
  next: ./troubleshooting.md
---

# Run klyft with systemd

Start with [klyft installed](../start/install.md) and a project that passes `klyft verify`. These commands use the default project directory, `/etc/klyft`.

!!! steps "Install and start the service"
    1. **Preview the installation.** Check the project path before making changes.

       ```bash
       klyft install --dry-run
       ```

    2. **Install the service.** This creates the `klyft` account, binary and unit. The service stays stopped.

       ```bash
       sudo klyft install
       ```

    3. **Check file access.** Place your project in `/etc/klyft`, with `klyft.toml` directly inside it. Verify as the service account.

       ```bash
       sudo -u klyft -g klyft /usr/local/bin/klyft verify /etc/klyft
       ```

       If verification fails, check that `klyft` can read the files and list and traverse the directories.

    4. **Start the service and enable it at boot.** After verification prints `OK`, run both commands.

       ```bash
       sudo systemctl enable --now klyft
       sudo systemctl status klyft
       ```

       Look for `active (running)`. Check the logs with `journalctl -u klyft`.

After editing the project, reload it with `sudo klyft apply /etc/klyft`.

## Stop or remove the service

To stop temporarily, run `sudo systemctl stop klyft`. To uninstall, preview the removal plan first.

```bash
klyft uninstall --dry-run
```

If the plan matches what you intend to remove, uninstall the unit and `/usr/local/bin/klyft`. This keeps the project and service account.

```bash
sudo klyft uninstall
```

For other removal options, check [known issues](./known-issues.md) first.
