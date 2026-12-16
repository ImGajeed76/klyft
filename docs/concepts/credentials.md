---
title: Credentials and authorization
description: Your API decides who can act. The credential source determines which identity the API sees.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/credentials
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: intermediate
  time_estimate: 4m

  status: stable

  aliases: [credentials, secrets, tokens, authentication, authorization, permissions, api key]
  prev: ./expressions.md
  next: ./runs.md
---

# Credentials and authorization

klyft has no user accounts or roles. Hiding a button with `visible` or greying it out with `disabled` changes the interface. Your API still needs to check each call.

## Personal or shared access

- **Personal credentials** use `input = true`. Each visitor enters their own values on **Unlock**. klyft stores them for a month in cookies that page scripts cannot read. **Forget** clears them.
- **Shared credentials** use `env = "VAR"`. Everyone who can reach the instance uses that same API identity. Restrict access to the people who should have those permissions.

Skiff uses a visible `text` username and a masked `secret` token. See [the token setup](../how-to/connect/authenticate.md) and [credential settings](../reference/klyft-toml.md).

## Where credentials go

By default klyft attaches credentials to requests with the same scheme, host and port as `api.base_url`. An explicit [request credential list](../reference/request.md) can change that destination. Check the credential’s `value` expression too, since it can include other credentials.

## What the browser remembers

Run details and error messages can stay in browser storage. klyft redacts matching secret credential values of six bytes or more in outputs and run details. Visible usernames can appear unchanged. Keep sensitive data out of public metadata and use [one-time results](../how-to/copy-results.md) for newly issued keys.

A request that reads a credential in `[meta]` fails verification.

!!! output "klyft verify" { type=danger }
    ```text
      Error    requests/deploy.toml
               meta "title" reads a credential
                 Meta is sent to the browser and kept in its storage, so a credential
                 named here would outlive the run.
      Hint     Describe what happened, not what it authenticated with.
    ```
