---
title: Your first klyft
description: Build a working dashboard from an empty directory in about ten minutes, against a real API that needs no signup, then learn what each file you wrote is doing.
authors:
  - handle: imgajeed
  - name: Claude
    url: https://claude.ai

docolin:
  schema_version: 1
  kind: tools/klyft/tutorial/overview
  type: tutorial

  applies_to:
    - klyft
    - no-credentials-needed

  language: en
  difficulty: beginner
  time_estimate: 12m

  status: stable

  aliases: [tutorial, getting started, quickstart, first config, hello world]

  next: ../concepts/overview.md
---

# Your first klyft

!!! info "In one line"
    Use `klyft init` to start a project, then connect a dashboard to GitHub's public API in three TOML files.

We will point klyft at GitHub's public API, because it needs no credentials and returns a list worth displaying. Everything here works the same against your own API.

!!! note "What you need"
    The `klyft` binary, a terminal and a connection to GitHub. To try a complete dashboard offline first, run `klyft demo`, enter any made-up username and token, and press Ctrl+C in the terminal when you finish.

## Build it

!!! steps "From an empty directory to a dashboard"
    1. **Create the project.**

       `init` creates `klyft.toml` and `views/overview.toml`. We'll put the GitHub request in a separate file so you can reuse it on another page.

       ```bash
       klyft init repo-browser
       cd repo-browser
       mkdir requests
       ```

    2. **Point klyft at the API.**

       Replace the contents of `klyft.toml` with the following configuration.

       ```toml title="klyft.toml"
       title = "Repo browser"

       [api]
       base_url = "https://api.github.com"

       [[sidebar]]
       icon = "book-marked"
       name = "Repositories"
       view = "overview"
       ```

       `base_url` is what relative paths resolve against. The sidebar entry opens `views/overview.toml`.

    3. **Describe the one call we need.**

       At the config root this request has ID `list-repos`.

       ```toml title="requests/list-repos.toml"
       [input]
       user = { default = "torvalds" }  # (1)!

       [send]
       path = "/users/{{ user }}/repos"

       [send.query]
       per_page = 100
       sort = "updated"

       [output]
       repos = "{{ response }}"         # (2)!
       ```

       1. Declares what this request needs. With a default, it runs even when nobody supplies one.
       2. Names what the request contributes. GitHub answers with a JSON array, so `response` *is* the list. Only `repos` leaves this file.

    4. **Write the view.**

       Replace the contents of the generated `views/overview.toml` with this view.

       ```toml title="views/overview.toml"
       title = "Repositories"
       icon = "book-marked"

       [[request]]
       use = "list-repos"

       [[widget]]
       type = "stat"
       label = "Repositories"
       span = 4
       value = "{{ len(repos) }}"

       [[widget]]
       type = "stat"
       label = "Total stars"
       span = 4
       value = "{{ sum(map(repos, .stargazers_count)) }}"

       [[widget]]
       type = "table"
       label = "Repositories"
       source = "{{ repos }}"
       empty = "No public repositories."

       [[widget.column]]
       label = "Name"
       value = "{{ row.name }}"
       mono = true

       [[widget.column]]
       label = "Language"
       value = "{{ row.language }}"

       [[widget.column]]
       label = "Stars"
       value = "{{ row.stargazers_count }}"
       ```

    5. **Check it before running it.**

       ```bash
       klyft verify
       ```

       !!! output
           ```text
             OK  3 files checked in /home/you/repo-browser
           ```

    6. **Run it.**

       ```bash
       klyft serve
       ```

       Open the printed URL, normally <http://127.0.0.1:55938>. Two stats appear above a table of repositories.

Your project now contains three files.

- klyft.toml
- requests
    - list-repos.toml
- views
    - **overview.toml**

{ .tree }

## What you just wrote

Four ideas, and they are most of klyft.

**IDs include the namespace.** `requests/list-repos.toml` is the request `list-repos`, which is what `use = "list-repos"` refers to. There is no registry to keep in step.

**A request declares an interface.** `[input]` is everything it needs, `[output]` is everything it gives back. The raw response never leaves the request; only `repos` does. That is what makes the same file reusable from a form, a klyft's submit, or another request's polling loop.

**Order decides what is visible.** The `[[request]]` block sits above the widgets, so the widgets can read `repos`. Move it below them and klyft refuses to start, because `repos` would not exist yet at that point. See [the evaluation model](../concepts/model.md).

**Expressions are one language everywhere.** `{{ len(repos) }}` in a stat and `{{ row.name }}` in a column are the same [expr-lang](https://expr-lang.org) in the same braces. Inside a table column, `row` is the current item.

## Change something

Leave the server running. After each edit, use the `klyft apply` command printed at startup in a second terminal, then refresh the browser. If the server could not register for reloads, stop it with Ctrl+C and run `klyft serve` again.

!!! accordion
    - **Show a different user's repositories**

      Change the default in `requests/list-repos.toml`:

      ```toml
      user = { default = "sindresorhus" }
      ```

      Once the server reloads, the whole dashboard follows. Nothing else referenced the name.

    - **Add an archived count**

      A third stat, above the table:

      ```toml
      [[widget]]
      type = "stat"
      label = "Archived"
      span = 4
      value = "{{ len(filter(repos, .archived)) }}"
      ```

      Three stats at `span = 4` fill one row of klyft's twelve columns.

    - **Break it on purpose**

      Rename `repos` to `repositories` in `[output]` but not in the view, then run `klyft verify`. You get a load-time error naming the file, rather than a page of empty boxes. That is the payoff of klyft knowing every name in scope without running anything.

    - **See what an empty result looks like**

      Point `user` at an account with no public repositories. The table shows the sentence you wrote in `empty`. Leave it out and you get klyft's flat "Nothing to show.", which is true and tells the reader nothing.

## What is not here

This dashboard only reads. Changing something upstream needs two things we have not touched:

!!! cards { cols=2 }
    - [A klyft](../reference/klyft.md){ icon=list-checks }
      Steps that collect values, then a submit. Writes happen in submit and nowhere else, so there is exactly one path that changes anything.

    - [A credential](../concepts/credentials.md){ icon=key-round }
      Prompted or read from the environment, never readable by page JavaScript, and never sent to a host other than your `base_url`.

## Where to go next

!!! cards { cols=2 }
    - [The evaluation model](../concepts/model.md){ icon=arrow-down-narrow-wide }
      The one concept worth understanding properly. Everything else follows from it.

    - [Wiring and scope](../concepts/wiring.md){ icon=cable }
      How values cross between units, and why nothing is inherited.

    - [Request files](../reference/request.md){ icon=book-open }
      Every field, including polling for operations that take minutes.

    - [Polling a long operation](../how-to/poll-a-long-operation.md){ icon=timer }
      The task version, for an API that answers with a job id.
