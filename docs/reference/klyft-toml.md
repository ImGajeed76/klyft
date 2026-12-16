---
title: klyft.toml
description: "The instance file: which API to talk to, which credentials to attach, what the sidebar shows, which port to listen on, and how to restyle the whole thing with a shadcn theme."
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/reference/klyft-toml
  type: reference

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 9m

  status: stable

  aliases: [klyft.toml, global config, api, base_url, sidebar, theme, port, credential]

  prev: ./view.md
  next: ./cli.md
---

# klyft.toml

!!! info "In one line"
    Everything that is not a request, form, klyft, or view: the upstream, the credentials, the navigation, the port, and the theme.

`klyft.toml` sits at the root of the config directory, beside the four unit directories.

```toml title="klyft.toml"
title = "Skiff"

[api]
base_url = "https://skiff.example.internal/v1"
tls_verify = false
timeout = "20s"

[[credential]]
name = "token"
input = true
label = "API token"
attach = "header"
header = "Authorization"
value = "Bearer {{ credential.token }}"

[[sidebar]]
icon = "layout-dashboard"
name = "Overview"
view = "dashboard"

[[sidebar]]
divider = true

[[sidebar]]
icon = "rocket"
name = "Deploy"
klyft = "deploy"

[theme]
base_color = "stone"
accent = "blue"
radius = "small"
```

## Constants

```toml title="klyft.toml"
[constants]
regions = ["eu", "us"]

[constants.tones]
live = "good"
failed = "bad"
```

Use `global.regions` or `global.tones[row.status]` in any unit. Only this table is available through `global`. An unknown literal key fails verification. A computed key is looked up at runtime.

Each definition file can also declare its own `[constants]`. Read those names directly. A local `regions` can coexist with `global.regions`. Constants hold literal TOML data and cannot contain expressions. No input, element, calculation or imported output can overwrite a local constant. The root name `global` is reserved.

## Top level

Use the exact spelling shown for configuration keys. Klyft rejects `[Input]` and `[[Submit]]` because the schema requires `[input]` and `[[submit]]`. Names you choose for constants, data fields and output keys keep their case.

| Field | Type | Default | Meaning |
| ------- | ------ | ------- | ------- |
| `title` | string | `klyft` | Names the instance in the browser tab and the sidebar header. |

## `[server]`

| Field | Type | Default | Meaning |
| ------------ | ------- | ------------- | ------- |
| `bind` | string | `127.0.0.1` | The address klyft listens on. |
| `port` | integer | `55938` | The port klyft listens on. |

The default is 55938 because that is KLYFT on a phone keypad.

!!! danger "Reaching the port is reaching your API"
    klyft holds the credentials you gave it and authenticates nobody. Authorization is the upstream's job, and a config whose credentials all come from `env` asks a visitor for nothing at all: there is no unlock screen, because there is nothing to unlock.

    So it listens on loopback until you say otherwise. Set `bind = "0.0.0.0"` to reach it from another machine, and put something in front of it that does ask, as [Credentials](../concepts/credentials.md) describes. klyft says which address it bound on startup when it is not loopback.

    While it is on loopback it also refuses a request addressed to any other name, which is what stops a page whose hostname was made to resolve to `127.0.0.1` from reaching it. A wider bind lifts that, since an instance behind a proxy arrives under whatever name you gave it.

## `[api]`

| Field | Type | Default | Meaning |
| ------------ | -------- | ------- | ------- |
| `base_url` | string | none | What relative request paths resolve against. |
| `tls_verify` | boolean | `true` | Whether upstream certificates are checked. Requests may override it. |
| `timeout` | duration | `30s` | The default bound on a single HTTP call. Requests may override it. |

`base_url` is optional. A config whose requests all use absolute paths does not need one, though a request whose path is relative and does not start with an expression is a load error. A path starting with `{{` is left alone, since it may render its own scheme and host; if it turns out not to, the request fails when it runs.

!!! warning "It carries a scheme, a host and a path, and nothing else"
    A request joins its own path onto those three. A query or a fragment on the base is refused at load, because neither would ever be sent and an API key put in one would quietly go nowhere. For a key in the query string, use a credential with `attach = "query"`.

!!! warning "`tls_verify = false` is for a self-signed upstream on your own network"
    It disables certificate checking for every request that does not override it. Setting it at the top level because one endpoint has a bad certificate turns it off for all of them; set it on that request instead.

## `[[credential]]`

Declare one block per credential and give each a unique name. Unlock shows every `input = true` field in declaration order. All are required. Credentials with `env` stay off the form.

By default, requests to the configured API include all credentials. Set [`send.credential`](request.md#send) to select a subset for a request. Unlock still asks for every prompted field.

| Field | Type | Meaning |
| -------- | ---------- | ------- |
| `name` | string | How it is named in expressions, as `credential.<name>`. |
| `input` | boolean | Ask the visitor on first use. |
| `type` | string | With `input = true`, use `text` for a visible username or `secret` for a masked value. The default is `secret`. Text values can appear in API data and result rows. Both types support Unicode and use the same cookie and forwarding rules. |
| `env` | string | Read from the process environment instead of asking. |
| `label` | string | The field's label on the unlock screen. |
| `help` | string | Placeholder shown while the field is empty. |
| `attach` | string | `header`, `cookie`, or `query`. |
| `header` | string | The header name, when `attach = "header"`. |
| `cookie` | string | The cookie name, when `attach = "cookie"`. |
| `query` | string | The parameter name, when `attach = "query"`. |
| `value` | expression | What is sent. Omit it to send the value as entered. |

`value` is what lets a bare token be wrapped in whatever scheme the upstream wants:

=== "Bearer token"
    ```toml
    attach = "header"
    header = "Authorization"
    value = "Bearer {{ credential.token }}"
    ```

=== "A scheme of the API's own"
    ```toml
    attach = "header"
    header = "Authorization"
    value = "Token={{ credential.token }}"
    ```

=== "Query parameter"
    ```toml
    attach = "query"
    query = "api_key"
    value = "{{ credential.key }}"
    ```

A prompted credential is stored in an `HttpOnly`, `SameSite=Strict` cookie that page JavaScript can never read, `Secure` whenever klyft is served over TLS. Credentials attach only to requests resolving against the base URL. See [Credentials](../concepts/credentials.md).

## `[[sidebar]]`

One row of navigation. An entry is a divider, or it points at exactly one destination.

| Field | Type | Meaning |
| --------- | -------- | ------- |
| `name` | string | The row's text. |
| `icon` | string | A [Lucide](https://lucide.dev/icons) name. |
| `view` | view id | Open this view. |
| `klyft` | klyft id | Open this klyft. |
| `divider` | boolean | Draw a separator instead of a link. |

Order in the file is order in the sidebar.

## `[theme]`

klyft's interface is [shadcn](https://shadcn-svelte.com)'s design system, using their token names and their literal values. A theme put together in their picker therefore transfers by copying the words across.

| Field | Type | Meaning |
| ------------ | ------ | ------- |
| `base_color` | string | The neutrals: backgrounds, borders, muted text. |
| `accent` | string | The primary colour on top of the base. |
| `radius` | string | The corner size. |
| `preset` | string | A shadcn preset code carrying every choice at once. |

=== "base_color"
    `neutral` · `stone` · `zinc` · `mauve` · `olive` · `mist` · `taupe`

=== "accent"
    `neutral` · `stone` · `zinc` · `amber` · `blue` · `cyan` · `emerald` · `fuchsia` · `green` · `indigo` · `lime` · `orange` · `pink` · `purple` · `red` · `rose` · `sky` · `teal` · `violet` · `yellow` · `mauve` · `olive` · `mist` · `taupe`

=== "radius"
    `none` · `small` · `default` · `medium` · `large`

### Presets

A shadcn preset code is self-contained: every choice is encoded in the string, so klyft decodes it locally and contacts nothing.

```toml
[theme]
preset = "b3Z38FSGjA"
radius = "none"   # (1)!
```

1. Anything you set explicitly overrides what the preset chose. A code is a starting point rather than a replacement for saying what you mean.

A preset can name things klyft does not have, such as a web font or a different icon library. klyft applies what it can and says what it ignored:

!!! output "klyft serve"
    ```text
      Warning  klyft.toml
               the preset asks for font, font_heading, chart_color, which klyft does not have; the rest of it applies
    ```

    That code carries `zinc`, `blue` and `small`, which klyft applies, and a web font, a heading font and a chart palette, which it has no use for.

Anything left unset keeps klyft's default. Light and dark are both built in and follow the visitor's choice.

### What a theme changes

The same page, three themes, in whichever mode you are reading this in. Nothing but the `[theme]` block differs between them.

=== "stone · blue · small"
    ```toml
    [theme]
    base_color = "stone"
    accent = "blue"
    radius = "small"
    ```

    ![The deployments dashboard in a stone and blue theme](../images/deployments-light.png){ .light-only }
    ![The deployments dashboard in a stone and blue theme](../images/deployments-dark.png){ .dark-only }

=== "zinc · emerald · default"
    ```toml
    [theme]
    base_color = "zinc"
    accent = "emerald"
    radius = "default"
    ```

    ![The deployments dashboard in a zinc and emerald theme](../images/theme-emerald-light.png){ .light-only }
    ![The deployments dashboard in a zinc and emerald theme](../images/theme-emerald-dark.png){ .dark-only }

=== "mauve · violet · large"
    ```toml
    [theme]
    base_color = "mauve"
    accent = "violet"
    radius = "large"
    ```

    ![The deployments dashboard in a mauve and violet theme](../images/theme-violet-light.png){ .light-only }
    ![The deployments dashboard in a mauve and violet theme](../images/theme-violet-dark.png){ .dark-only }

Any combination of the values above works, and so does any shadcn preset code. The badge colours are the one thing a theme does not repaint: `good`, `warn` and `bad` are klyft's own, so a status stays readable whichever palette you pick.

## See also

- [Credentials](../concepts/credentials.md), for what a credential does once it is declared.
- [The CLI](./cli.md), for `klyft verify` and the flags that override the port.
