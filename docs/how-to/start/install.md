---
title: Install klyft
description: Install the klyft command with Go and check that your shell can find it.
authors:
  - handle: imgajeed
  - name: ChatGPT
    url: https://chatgpt.com
  - name: Gemini 4 Neon
    url: https://gemini.google.com

docolin:
  schema_version: 1
  kind: tools/klyft/how-to/install
  type: how-to

  applies_to:
    - klyft

  language: en
  difficulty: beginner
  time_estimate: 3m

  status: stable

  aliases: [install, go install, cli, binary, setup, path]
  prev: ../../index.md
  next: ../../tutorial/overview.md
---

# Install klyft

You’ll need [Go](https://go.dev/doc/install) 1.26.5 or newer.

```bash
go install github.com/ImGajeed76/klyft/cmd/klyft@latest
klyft --help
```

When you see the command list, you can run `klyft demo` or [edit the Skiff example](../../tutorial/overview.md).

??? tip "If your shell cannot find klyft"
    Check where Go installs executables.

    ```bash
    go env GOBIN GOPATH
    ```

    Use `GOBIN` (first line), or `bin` under `GOPATH` if blank. In Bash or Zsh, update the current shell.

    ```bash
    gobin=$(go env GOBIN)
    export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
    ```

    Run `klyft --help` again. To keep the change, add the two lines to your shell’s startup file.
