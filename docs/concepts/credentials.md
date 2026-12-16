---
title: Credentials and authorization
description: How a secret reaches the upstream without reaching the browser, why a credential never travels to a third-party host, and why klyft enforces no permissions of its own.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/credentials
  type: explanation

  applies_to:
    - klyft

  language: en
  difficulty: intermediate
  time_estimate: 6m

  status: stable

  aliases: [credentials, secrets, tokens, authentication, authorization, permissions, api key]

  prev: ./expressions.md
  next: ./runs.md
---

# Credentials and authorization

!!! info "In one line"
    A credential is prompted or read from the environment, never reaches page JavaScript, and is only ever sent to the host your `base_url` names.

## Declaring one

Credentials are global, in `klyft.toml`. Each says where it comes from and where it goes.

```toml title="klyft.toml"
[[credential]]
name = "token"                          # (1)!
input = true                            # (2)!
label = "API token"
help = "Create one on your account page, under API tokens"
attach = "header"                       # (3)!
header = "Authorization"
value = "Bearer {{ credential.token }}" # (4)!
```

1. The name it has in expressions, as `credential.token`.
2. Ask the visitor on first use. The alternative is `env = "KLYFT_TOKEN"`, which reads it from the process environment and never asks.
3. One of `header`, `cookie`, or `query`, with the matching field name beside it.
4. What is actually sent, so a bare token can be wrapped in whatever scheme the upstream expects. Compiled at load, with only `credential` in scope: the block is global, so it cannot know which request is attaching it.

!!! info "Where redaction applies"
    Use `type = "text"` for a visible username. If a username is also an environment ID such as `staging`, that ID stays intact in request outputs, titles and result rows. Use `secret`, the default, for tokens and passwords.

    klyft replaces matching secret values and their percent-encoded forms with `[redacted]` in outputs and run details. Request diagnostics also mask visible usernames. These replacements apply to values at least six bytes long. Masking a credential of `1` would blank every digit in every message.

    The one message that names an endpoint, the transport error, does not rely on that at all. It is built from a URL rendered with every credential blank, so there is nothing in it to recognise.

!!! warning "This is not a wall between you and your own config"
    klyft scrubs the values it holds. It does not chase what your config did with one.

    If a `[send.header]` encodes a token and the upstream hands the result back into an `[output]`, that value reaches the page, and klyft will not recognise it. The same goes for anything you split, hash or re-encode. Guessing at it means comparing your expression against a decoy render, which mistakes a branch on a credential for the credential itself and blanks ordinary words out of correct pages. That is worse than the thing it guards.

    The config author is the operator here. klyft's job is to not leak a token on its own, not to stop you from writing one onto a page on purpose.

!!! danger "A credential goes on the wire and nowhere else"
    It may be read in the four places that build the request, `path`, `[send.header]`, `[send.query]` and `[send.body]`, and in a credential's own `value`. Nowhere else, and an `[input]` is refused along with the rest.

    That refusal is what makes the others hold. An input reading a credential would put it under a name that `[output]` may read, and an output reaches the caller's scope, a widget, and the browser. `[meta]` is refused for the same reason, and would be reachable through an input in one hop otherwise.

    An `[input]` naming the environment variable a credential reads is the one way around all of this, and klyft warns rather than refusing. The same secret arrives under a name none of these checks watch, and from there it is an ordinary value. That may be exactly what you want, for a token an API expects somewhere klyft does not put it, so klyft says what it sees and leaves the decision with you.

## Where the secret lives

=== "input = true"
    The visitor is asked on first use. The value goes into a cookie that is:

    - **`HttpOnly`**, so page JavaScript can never read it. klyft attaches it server-side.
    - **`SameSite=Strict`**, so another site cannot cause your browser to send it. A cookie is shared across a whole registrable domain though, so a neighbouring subdomain is not another site by that rule. klyft's own refusal counts `same-site` as foreign for exactly that reason.
    - **`Secure`** whenever klyft is served over TLS.

    No credential is written to disk. klyft has no database, so the server holds one only for as long as it is handling a request, and a restart leaves nothing behind on the server.

    The cookie is a different question. It lasts a month, so restarting klyft does not sign anyone out. `POST /forget` expires it.

=== "env = NAME"
    The value is read from the process environment at run time and the visitor is never asked. This is the right choice for an instance that acts as one identity, and for anything running unattended.

    A secret in the environment also stays out of the config file, which matters because config files end up in version control.

!!! note "A redirect off the host is refused"
    klyft follows a redirect only while it stays on the host it was pointed at, and never from `https` down to plain `http`. A redirect is the one way bytes can leave an approved origin after the credential has been attached, and Go drops only the headers it knows about, while `attach = "header"` takes any name. A refused redirect ends the request with the `error` outcome and says what it refused.

!!! danger "Never write a secret into a config file"
    Use `input` or `env`. A token pasted into `klyft.toml` is a token in your repository history, and it will outlive the reason you put it there.

## A credential cannot walk to another host

This is the part with real security consequences, and it is not something you configure. It is the default rule:

**Credentials attach only to requests that resolve against the base URL.**

```toml title="requests/probe.toml"
[send]
path = "https://api.example.com/status"  # absolute, different host
```

That request receives **no credentials at all**. Your upstream token is not sent to `api.example.com`, and there is nothing to remember: writing a request against some public API cannot leak the token you configured for your own service.

An absolute path that happens to name the same host as the base URL is still the base, and still receives credentials. The rule is about where the bytes go, not how the path was spelled.

To change what a single request sends:

```toml
[send]
credential = ["token"]  # only this one
```

```toml
[send]
credential = []         # explicitly none
```

Omit the field and the default rule applies.

!!! warning "Naming one credential can send two"
    A credential's `value` is rendered with every credential in scope, so a named credential takes along whatever its wrapper reads. Point a request off the base URL naming `public`, and give `public` a value of `{{ credential.secret }}`, and `secret` goes too although nothing named it.

    klyft neither checks this nor reports it. Which credentials a request carries is decided in the file, so read what a wrapper reads before naming it on a request that leaves the base URL.

## Who can act

On an internal deployment, the operator maintains the TOML and the configured API decides which requests to allow. With personal tokens, the API can apply each person's permissions. With a shared environment token, it sees one identity for everyone using that token. klyft has no accounts or roles of its own.

Suppose an operator can deploy to both staging and production. The API can accept either request. The operator still needs to know which environment a button targets. That is why klyft pauses a row action when it cannot resolve the configured row name.

!!! warning "Hiding a control is presentation, not protection"
    Setting `visible` or `disabled` on a button changes what a page draws. It does not stop anything. Anyone who can reach a klyft instance can reach its endpoints, and the only thing standing between them and the upstream is the upstream's own authorization.

That is a deliberate design position rather than a gap:

- **One place decides.** If klyft also had rules, you would have two systems that could disagree about who may deploy to production, and the interesting failures live in that disagreement.
- **Errors stay honest.** When the API refuses, klyft shows the refusal in the API's own words rather than paraphrasing it into something friendlier and less true.
- **Least privilege is available upstream.** If a visitor should not be able to delete things, give the instance a token that cannot delete things. That holds however they reach the API.

The practical shape of this: **a klyft instance is exactly as trusted as the credential you give it.** Put it behind whatever you use to protect any other internal service, and scope its token to what it actually needs.

## Meta and credentials

A request's [`[meta]` block](../reference/request.md#meta) may not read a credential, and klyft refuses at load if it does:

!!! output "klyft verify" { type=danger }
    ```text
      Error    requests/deploy.toml
               meta "title" reads a credential
                 Meta is sent to the browser and kept in its storage, so a credential
                 named here would outlive the run.
      Hint     Describe what happened, not what it authenticated with.
    ```

A klyft's [`[meta]` block](../reference/klyft.md#meta) is refused on the same grounds. Its result screen travels the same way.

## See also

- [`klyft.toml` reference](../reference/klyft-toml.md#credential), for every field on a credential.
- [Request files](../reference/request.md#send), for `credential` and `tls_verify` overrides.
