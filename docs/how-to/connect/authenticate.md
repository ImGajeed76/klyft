---
title: Authenticate with a per-user token
description: Prompt each user for an API token in klyft.toml and attach it automatically to requests against your base URL.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/authenticate
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 5m

  status: stable

  aliases: [authenticate, token, bearer, api key, unlock, credential, per-user]
  prev: ./connect-api.md
  next: ../filter-table.md
---

# Authenticate with a per-user token

Start with the [dashboard configuration](./connect-api.md) and an API that accepts bearer tokens. Check that `base_url` points to the API that should receive the token.

## Add a prompted credential

Append `[[credential]]` to `dashboard/klyft.toml` to prompt users for a token.

```toml title="dashboard/klyft.toml"
[[credential]]
name = "api_token"
input = true
type = "secret"
label = "API token"
help = "Paste your personal API token"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.api_token }}"
```

The `secret` field masks the token while you type. For other header formats or an environment variable, see the [credential settings](../../reference/klyft-toml.md).

## Unlock and test

Verify and reload, or run `klyft serve ./dashboard` if stopped.

```bash
klyft verify ./dashboard
klyft apply ./dashboard
```

Refresh the dashboard. Enter your **API token** and choose **Unlock**. For the simulated Skiff API, use any made-up value.

Choose **Forget** in the navigation menu to clear the saved token. See [Credentials and authorization](../../concepts/credentials.md) for how klyft stores and forwards it.
