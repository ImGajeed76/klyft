---
title: Known issues
description: Check these limitations before removing a service, choosing an install directory or diagnosing a failed reload.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/known-issues
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 4m

  status: stable

  aliases: [known issues, limitations, bugs, purge, systemd, polling, pre-alpha]
  prev: ./troubleshooting.md
  next: ../../concepts/model.md
---

# Known issues

!!! warning "Purge can delete the wrong project"
    If your service path starts with `/etc/klyft` followed by non-ASCII whitespace, `--purge` can delete the unrelated `/etc/klyft` directory. Use plain `sudo klyft uninstall` to keep project files.

A systemd drop-in, even a system-wide timeout setting, can have the opposite effect. Purge leaves `/etc/klyft` in place.

## Missing install directories

A dry run can accept a missing directory under a symlink into a home or temporary directory. If the installer creates several directories, the service account may lack access to the parents. Create the project directory first, then [verify access as the service account](./systemd.md).

## Reload and port errors

If `/tmp/klyft-<uid>` is a file where klyft expects a directory, `apply` can miss a running server. For the installed service, use `sudo systemctl reload klyft`.

If the port is busy and klyft cannot read `/run/klyft`, the error may only mention permissions. Use `--port 8080` to run a different project on another port.

## Polling timeouts

A timeout log can show the initial HTTP success status even if later status checks failed. Open **Runs** to see the last polling error.
