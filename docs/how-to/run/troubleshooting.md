---
title: Troubleshoot common errors
description: Find the next check when a project fails to load, a table is empty or a change never appears.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/troubleshooting
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 6m

  status: stable

  aliases: [troubleshooting, errors, debug, reload, port, tls, credentials]
  prev: ./systemd.md
  next: ./known-issues.md
---

# Troubleshoot common errors

!!! accordion
    - **Port already in use**

      Another process is listening on the requested port. For the same project, reload with `klyft apply ./skiff`. Otherwise pass `--port 8080` or change `[server]` `port` in `klyft.toml`.

    - **Project directory missing**

      Pass the folder containing `klyft.toml`, as in `klyft verify ./skiff`. If you need a new project, run `klyft init dashboard`.

    - **Configuration errors on verify or serve**

      Run `klyft verify ./skiff --verbose` with your project directory to list files and errors. Fix the first error, then verify again. Warnings alone allow startup.

    - **`klyft apply` cannot find or reload the server**

      Run `klyft apply ./skiff` with the same user and project directory as `klyft serve` or `klyft demo ./skiff`. For the installed service, use `sudo klyft apply /etc/klyft`.

      A failed reload leaves the old configuration active. Check the server’s terminal for errors. Changes to `bind` or `port` require a restart.

    - **Empty table**

      Clear the filters first. If the dashboard shows a request error, check the message and the API’s logs. If the request succeeded, check that `[output]` matches the JSON. An array uses `response`, while an object with a `data` array uses `response.data`.

    - **TLS or redirect errors**

      For `cause=tls`, check the certificate and hostname from the machine running klyft. If the API redirects to a different host or from HTTPS to HTTP, point `base_url` directly at the final HTTPS address.

    - **Unlock or API errors 401 and 403**

      Choose **Forget** in the navigation menu and enter your credentials again. Check the [credential settings](../../reference/klyft-toml.md) and that your account has permission for the operation.

    - **The service cannot read the project**

      Check the path and permissions [as the service account](./systemd.md). Home and temporary directories are off limits to the service.
