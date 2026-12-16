---
title: Expressions
description: Learn when an expression keeps its value type and when klyft turns it into text.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/concepts/expressions
  type: explanation

  applies_to:
    - klyft
    - expr-lang

  language: en
  difficulty: beginner
  time_estimate: 4m

  status: stable

  aliases: [expressions, expr-lang, templates, interpolation, truthiness, braces]
  prev: ./wiring.md
  next: ./credentials.md
---

# Expressions

In a field that accepts expressions, double braces enclose [Expr](https://expr-lang.org/docs/language-definition) code. A single expression keeps its type. Mixing it with text produces a string.

- `source = "{{ filtered }}"` passes a list to a table.
- `value = "{{ row.memory_mb }} MB"` turns a number into text such as `348 MB`.

Literal TOML values also keep their types. For example, `page_size = 10` is an integer. Whitespace around a single expression does not change its type.

## Common expressions

| Expression | What it does |
| --- | --- |
| `response.data` | Read a field from the parsed response body. |
| `map(response.data.services, .requests)` | Pull one field from every item in a list. |
| `sum(map(response.data.services, .requests))` | Sum numeric values in a list. |
| `filter(deployments ?? [], .service contains search)` | Keep matching items, falling back to an empty list. |
| `len(filter(filtered, .status == 'live'))` | Count items in a list. |
| `deployments[0].service` | Index a list, then read a field. |
| `project?.id` | Safely read a field when the object may be nil. |
| `over_limit > 0 ? string(over_limit) + ' over limit' : 'Within plan'` | Branch, cast to string, and concatenate text. |

## Numbers and conditions

Whole numbers render without decimals (`/deployments/9001`). Signed and unsigned 64-bit JSON integers keep full precision for display, comparisons, `in`, table sorting, and row actions. Pass large IDs through directly, since arithmetic, casts, and helpers like `sortBy` use [expr-lang](https://expr-lang.org/docs/language-definition) numeric rules.

Conditions treat `false`, `nil`, zero, an empty string and empty JSON lists or objects as false. The strings `"false"` and `"0"` are nonempty, so both are true. Compare strings explicitly, as in `response.enabled == "true"`.

`klyft verify` rejects undeclared names and `$env`. A declared name can still have no value at runtime. For example, `project?.id` returns `nil` while the dropdown is empty. Use `??` to supply a fallback.

## Formatted text

Help text, label elements, validation messages, section descriptions, text widgets, empty states, custom review rows and confirmation prompts accept **bold** (`**bold**`), *italic* (`*italic*`), inline code (`` `code` ``) and links (`[label](destination)`).

```toml title="forms/target.toml"
help = "Project: **{{ project }}**"
```

Only the formatting in the file applies. A project name containing asterisks keeps them. Spans cannot nest. HTML and block Markdown have no special meaning.

Links can use an expression, as in `[Details]({{ url }})`. External links ask before opening unless the visitor has already granted permission. **Reset link permissions** in the navigation menu restores the prompt.
