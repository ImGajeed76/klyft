---
title: Expressions
description: One expression language, expr-lang, written between double braces, everywhere klyft accepts a computed value. A lone expression keeps its type; mixing text and expressions gives you a string.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/expressions
  type: explanation

  applies_to:
    - klyft
    - expr-lang

  language: en
  difficulty: beginner
  time_estimate: 6m

  status: stable

  aliases: [expressions, expr-lang, templates, interpolation, truthiness, braces]

  prev: ./wiring.md
  next: ./credentials.md
---

# Expressions

!!! info "In one line"
    Anything between `{{ }}` is [expr-lang](https://expr-lang.org), the same language in every field, and a lone expression keeps whatever type it evaluated to.

klyft has one expression language and no second one. There is no template language for strings and no JSONPath for reaching into a response. If you learn what goes between the braces once, you know every computed field in every file kind.

## Text or expression

A config string containing `{{` is an expression. Anything else is a literal.

```toml
label = "Service name"                        # (1)!
help  = "Must be unique in {{ environment }}" # (2)!
```

1. Ordinary text. Nothing to escape, nothing to evaluate.
2. Text with an expression in it. Evaluates to a string.

That rule is why a label reading `Service name` needs no ceremony, and why the docs never tell you to escape anything.

## A lone expression keeps its type

This distinction is load-bearing, and it is the one thing about expressions worth memorising.

=== "Type preserved"
    ```toml title="A single expression, nothing else"
    [send.body]
    full = "{{ include_disks }}"
    ```

    The braces wrap the *whole* value, so whatever it evaluates to arrives with its type intact. A boolean reaches the upstream as a JSON `true`, not the string `"true"`.

=== "Coerced to a string"
    ```toml title="A mix of text and expressions"
    [send.body]
    note = "disks: {{ include_disks }}"
    ```

    Text plus an expression can only mean one thing, so the result is a string: `"disks: true"`.

!!! warning "A stray space still counts as a mix"
    `"{{ x }} "` has a trailing space, so it is a mix and you get a string. If you meant to send a number or a boolean, keep the braces flush against the quotes.

You can also write a plain TOML value where klyft accepts a computed one, and it keeps its type for the same reason:

```toml
[send.body]
full = true      # a real boolean
cores = 4        # a real number
```

## What you can write

Everything in expr-lang's standard library, and nothing klyft added on top. There are no klyft-specific functions to learn, so the [expr-lang language definition](https://expr-lang.org/docs/language-definition) is the reference.

The operations that come up constantly in klyft configs:

| Expression | What it does |
| ---------- | ------------ |
| `response.data` | Reach into the parsed response body. |
| `map(response.data, .id)` | Pull one field out of every item in a list. |
| `filter(response.data, .status == "running")` | Keep the items that match. |
| `len(deployments)` | Count a list. |
| `deployments[0].service` | Index into a list, then a field. |
| `project == "" ? "none" : project` | A conditional. |
| `"projects/" + project` | Join strings. |

## Truthiness is narrow on purpose

`visible`, `disabled`, `until`, `success` and `check` evaluate as conditions. klyft's rule is deliberately unclever:

| Value | Counts as |
| ----------------------- | --------- |
| `true` / `false` | itself |
| absent or null | false |
| `""` | false, any other string is true |
| an empty list or object | false, any non-empty one is true |
| `0` | false, any other number is true |

!!! danger "There is no string-to-boolean coercion"
    The string `"false"` is **true**, because it is a non-empty string. So is `"0"`. Those are exactly the cases where a clever coercion rule surprises somebody at the worst moment, so klyft does not have one. If an API returns the text `"false"`, compare it: `{{ response.enabled == "true" }}`.

A condition reading a name that has no value yet is false rather than an error. That is ordinary in klyft, not exceptional: the chain always runs end to end, so a `visible` referring to a dropdown nobody has touched simply hides the thing.

A condition that cannot be evaluated at all is a different case. Reading a field off something that is not an object, `{{ deployment.status }}` where `deployment` is a list, is a mistake in the file rather than a value nobody has supplied yet. klyft logs it and answers as if the condition were not written: the thing is shown, and it is enabled. A config mistake should not remove something from the page without leaving a trace on it.

## Rendering to text

When an expression's result is shown, or built into a URL, it is rendered with one rule worth knowing: **a whole number never renders a decimal point**.

JSON decoding turns every number into a float, so without that rule a path built from an id would read:

!!! output "Without it" { type=danger }
    ```text
    /deployments/9001.000000
    ```

!!! output "What klyft renders"
    ```text
    /deployments/9001
    ```

## Errors surface at load

An expression that opens and never closes is a load error, not a string that silently keeps its braces:

!!! output "klyft verify" { type=danger }
    ```text
      ✗ requests/deploy.toml
        path: expression opens with {{ but never closes: /deployments/{{ id
    ```

Names are checked too. Because klyft knows the exact scope at every block, an expression naming something that is not there is caught before a browser sees the page. See [the evaluation model](./model.md).

## See also

- [Wiring and scope](./wiring.md), for which names an expression can reach and the builtins klyft supplies.
- [expr-lang's language definition](https://expr-lang.org/docs/language-definition), the full reference for the syntax itself.
