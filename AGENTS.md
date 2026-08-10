# AGENTS.md

This file is the canonical project guidance for this repo, shared across every AI coding agent (Claude Code, Codex, and others). It is auto-loaded context. Section 0 and sections 1 to 3 apply to all code in this repo, most of which is Go. Sections 4 to 14 are frontend and design guidance, and apply when writing templates, styling, or making UI decisions.

---

## 0. Project

klyft is a single self-hosted Go binary that renders a complete web UI from TOML config files. It ships with no integrations and knows nothing about any particular API. You point it at an HTTP API, describe that API in config, and get a usable interface for it: forms that collect input and fire requests, and dashboards that display what the API returns. Nobody writes code; the config is the product.

The one API it is pointed at is Skiff, an invented deployment service, as a config and a docs example, never as anything built in. Skiff does not exist: `cmd/klyft-fakeapi` serves it, `examples/skiff` describes it, and the docs walk through it, so nothing in the repo describes anybody's real infrastructure. Pre-alpha, nothing built yet. The full design lives in `tmp/klyft-spec.md` (gitignored, internal).

Core ideas:

- **Four file kinds, each with a declared interface.** A `request` has `[input]`, `[send]`, `[output]`. A `form` interleaves `[[element]]` and `[[request]]`. A `klyft` is steps, then submit, then a `[meta]` describing the result. A `view` interleaves `[[widget]]` and `[[request]]`.
- **Strict top to bottom.** Blocks execute in document order and only affect what comes after them. This makes the dependency graph a total order by construction, so there are no cycles, no fixpoint iteration, and one evaluation pass.
- **State is the merge of block outputs.** Each block's output is stored against that block; state at block N is the merge of outputs 0 through N-1, later wins. Re-running a block replaces its output wholesale.
- **Everything statically checkable.** The exact set of names in scope at any block is knowable without running anything, so `klyft verify` catches wiring mistakes before the browser does.
- **Nothing implicit.** `visible` and `disabled` are expressions the config author writes. No helpful magic, ever. If behaviour is not in the file, it does not happen. This extends to values crossing a boundary: a form receives only what its step wires in `[step.input]`, never what an earlier step happened to collect, and a request receives only its declared inputs. An unwired name is undefined, not inherited. Loading rejects a step that leaves one unwired, so a unit is portable: its `[input]` block is the complete list of what it needs.
- **klyft has no opinions about your API.** It does not guess that a button is a reboot, that a field is a hostname, or that a request is destructive. Anything klyft would have to *define the meaning of* belongs in the config: an icon, a button `style`, a validation `pattern`. If you find yourself picking a default that only makes sense for one particular API, that is the bug. A badge colour was exactly this: klyft held a list of status words it thought healthy, which was one API's vocabulary compiled in, so a config now says the `tone` itself.

Design goals:

- **The config is the whole truth.** Any behaviour a reader cannot find in a config file is a bug in the design. This overrides convenience every time.
- **Fail at load, not in the browser.** Prefer a load-time error naming both files and lines over a runtime surprise. Where something genuinely cannot be proven, say so rather than guessing.
- **Generic engine, no built-in opinions.** klyft knows HTTP and nothing else. Anything specific to one API belongs in a config file or the docs.
- **Authorization is the upstream's job.** klyft enforces nothing the API does not already enforce, and surfaces upstream errors verbatim. See 1.7.
- **Run lean** (1.8) applies: no database, no background jobs, the upstream API is the only source of truth.

Stack & conventions:

- **Language:** Go (1.26+). Single static binary, no cgo, nothing to install on the server.
- **Frontend:** server-rendered HTML with `html/template`. All evaluation happens server-side; the browser posts changes and swaps in returned markup.
- **Styling:** Tailwind CSS, built with the standalone Tailwind CLI. No Node toolchain in the build.
- **Components:** none installed, but the design system is [shadcn-svelte](https://github.com/huntabyte/shadcn-svelte) reimplemented. Tokens use their names and their literal values (`--background`, `--card`, `--primary`, `--ring`, `--sidebar-*`), so a theme built in their picker renders here unchanged and a `[theme]` block can name any of their palettes. Component classes (`k-btn`, `k-card`, `k-check`) mirror theirs (`cn-button`, `cn-card`, `cn-checkbox`) metric for metric. **Before writing or changing any element, read how shadcn does it and copy that**: clone their repo and look at `docs/src/lib/registry/styles/style-nova.css`. Do not invent a value where they have one. The only klyft-owned tokens are `--good`, `--warn` and `--bad`, because shadcn has no vocabulary for "this deployment is live".
- **Interactivity:** htmx. The browser posts a change and swaps in the HTML the server returns; that is the whole interaction model, and htmx expresses it in attributes (`hx-post`, `hx-trigger="change"`, `hx-target`, and `delay:` for the per-input debounce). Do not add a client-state library: there is no client state by design, and business logic never lives in the browser.
- **Icons:** Lucide.
- **i18n:** none. Do not add one without asking.
- **Theme:** light and dark.
- **Config format:** TOML, parsed with a library whose key ordering can recover document order across sibling arrays of tables. That behaviour is pinned by a test.
- **Expressions:** expr-lang only, in `{{ }}`, one syntax everywhere. There is no second expression language and no JSONPath.
- **Logging:** stdlib `log/slog`, a text handler on stderr at info level. Nothing is written to disk and nothing rotates; whatever supervises klyft owns its output. If rotation is ever wanted it is a feature to build, not a convention already in force.
- **Default port:** 55938. Debug mode binds its own port.
- **License:** Apache-2.0.
- **Docs:** docolin docos. The files live in `docs/`, grouped by Diátaxis category (`tutorial/`, `concepts/`, `reference/`, `how-to/`), each with a `doco_sitemap.yaml`; `tools/klyft/` is the *kind path* they publish under, not a directory. A doco is not plain markdown: it carries docolin frontmatter (`title`, `description`, `authors`, then a `docolin:` block with `schema_version`, `kind`, `type`, `applies_to`, `aliases`, `prev`/`next`) and uses docomd components, `!!! callouts`, `??? collapsibles`, `!!! cards`, `!!! steps`, `!!! accordion`, `=== tabs`, `!!! output`, `{ .tree }`, mermaid fences, inline `:icons:`. Write with them rather than writing plain markdown. Internal notes go in gitignored `tmp/`, never in the docs directory.
- **Punctuation:** Never use em or en dashes in prose. Use commas, periods, or restructure the sentence instead. `make prose` greps for them and is part of the gate. A double hyphen is not prose: a CLI flag, a CSS custom property and a mermaid arrow all need one, and the check deliberately ignores them.
- **Linting:** Never trust inline IDE diagnostics/squiggles. `make check` is the gate: format, `golangci-lint run`, the dead-code pass, the punctuation check, the stale-test-reference check, the cgo-free build and `go mod tidy -diff`, tests, then the same tests under `-race`. It must be clean, zero issues, before any commit. Use `make check-fast` while iterating. The linter is deliberately strict so "the code is fine" is a claim a machine checks rather than one a reader makes by eye. golangci-lint installs itself into the gitignored `./bin` on first run, pinned by `GOLANGCI_VERSION` in the Makefile. It is deliberately *not* a `go.mod` tool directive: that would drag its whole dependency tree into this module as hundreds of indirect requirements, and `go.mod` should say what klyft depends on, which is very little.
- **Dead code:** `make dead` runs `golang.org/x/tools/cmd/deadcode` over the whole module with tests as entry points, pinned by `DEADCODE_VERSION` and installed into `./bin` the same way. It answers reachability, which the linter cannot: `unused` works within a package, so anything exported reads as used the moment a sibling package *could* call it. deadcode reports and still exits 0, so the Makefile is what turns output into a failure. **It reports functions, not methods:** an orphaned method is not flagged, because satisfying an interface is a call the analysis cannot rule out. So a method with no callers still has to be found by reading, and `make dead` passing is not proof there is none.
- **Suppressions:** a `//nolint` needs a specific linter and a written reason; `nolintlint` enforces both. Fix the code rather than silencing it unless the linter is genuinely wrong, and say why in the comment.
- **Docs linting:** `make lint-docs` parses every doco with a snapshot of docolin's own docomd parser, under `tools/docslint/`, so a callout that splits a tab set or a `steps` block that draws empty fails a check rather than being noticed by eye. It needs bun, so it is deliberately *not* part of `make check`: the gate stays runnable with nothing but Go, and a check that skips when its tool is missing reports green having looked at nothing. See `tools/docslint/SOURCE.md` before touching the snapshot.
- **Test runner:** `go test ./...`. Co-locate `*_test.go` next to the source they cover. Table tests with expectations written inline, and config errors asserted on the diagnostic's own text, so a reworded message fails the test that quotes it rather than a file nobody reads. `make test-root` runs the install path as root in a throwaway container, since it creates a system account and writes into `/etc`; those tests skip everywhere else, so they are not part of `make check`.
- **Formatting:** `make fmt` (gofumpt plus goimports) before committing.
- **Commits:** Always use [Conventional Commits](https://www.conventionalcommits.org/) (`feat: ...`, `fix: ...`, `chore: ...`, `docs: ...`), matching the existing git history.

---

## Table of Contents

1. [Philosophy](#1-philosophy)
2. [Tooling & Libraries](#2-tooling--libraries)
3. [Code Quality](#3-code-quality)
4. [Spacing System](#4-spacing-system)
5. [Typography](#5-typography)
6. [Colors & Theme](#6-colors--theme)
7. [Components](#7-components)
8. [Animation & Motion](#8-animation--motion)
9. [Responsive Design](#9-responsive-design)
10. [UX Patterns](#10-ux-patterns)
11. [Interaction & States](#11-interaction--states)
12. [Accessibility](#12-accessibility)
13. [CSS Practices](#13-css-practices)
14. [Anti-Patterns](#14-anti-patterns)

---

## Severity Ratings

Each rule is rated by importance:

| Rating     | Label        | Meaning                                              |
| ---------- | ------------ | ---------------------------------------------------- |
| **\[5/5]** | Critical     | Breaking this creates serious UX problems. Must fix. |
| **\[4/5]** | Important    | Should follow unless there's a strong reason not to. |
| **\[3/5]** | Recommended  | Good practice, some flexibility allowed.             |
| **\[2/5]** | Nice-to-have | Implement when time allows.                          |
| **\[1/5]** | Optional     | Edge cases, special situations only.                 |

---

## 1. Philosophy

### 1.1 Every Element Earns Its Place \[5/5]

Every UI element must serve a clear purpose. If an element can be removed without losing functionality or clarity, remove it.

**Before adding any element, ask:**

- Does this help the user complete their task?
- Is this information necessary right now?
- Can this be combined with something else?
- Would the interface work without this?

**Remove:**

- Decorative dividers that don't separate meaningful sections
- Labels that repeat what's already obvious
- Icons that don't add meaning beyond the text
- "Helper" text that states the obvious
- Unnecessary borders and backgrounds
- Empty states that just say "empty"

### 1.2 Think Before You Build \[5/5]

Before writing any UI code, understand the context:

- **Purpose**: What problem does this interface solve? Who uses it?
- **Tone**: What feeling should the UI convey? (productive, calm, playful, serious)
- **Constraints**: Framework, performance budget, accessibility requirements.

Every design choice should be intentional. Don't produce generic, thoughtless UI. Don't default to the first thing that comes to mind. Consider the context, then make a deliberate choice.

### 1.3 Every Action Feels Natural \[5/5]

Users bring expectations from other applications they use daily. The interface should work the way users expect it to work, even if they're trying something for the first time.

**Core principle:** If a user tries an action by instinct (based on experience with other apps), it should work.

**Mental models to respect:**

- Ctrl/Cmd+S saves
- Ctrl/Cmd+Z undoes
- Escape closes modals/cancels
- Enter submits forms
- Tab moves between fields
- Right-click shows context menu
- Drag and drop reorders items
- Double-click edits/opens
- Clicking outside closes dropdowns/modals

**Platform conventions:**

- Follow OS conventions for keyboard shortcuts
- Match browser behavior for navigation (back, forward, refresh)
- Use familiar iconography (trash for delete, pencil for edit, plus for add)

### 1.4 Consistency Over Creativity \[5/5]

Internal consistency is more important than novelty. The same action should look and behave the same way everywhere.

**Maintain consistency in:**

- Button styles and sizes for same-level actions
- Spacing between similar elements
- Error message patterns
- Loading state presentation
- Modal/dialog structure
- Icon usage and sizing
- Color usage for same semantic meaning

### 1.5 Less Is More \[4/5]

Once a feature is released, it never goes away. Avoid adding features that don't offer high user value for the cost in maintenance, complexity, and payload size. When in doubt, leave it out.

This applies especially to providing two different APIs or patterns to accomplish the same thing. Prefer sticking to a single approach.

### 1.6 Prefer Small, Focused Modules \[4/5]

Keeping modules to a single responsibility makes the code easier to test, consume, and maintain. Ideally, individual files are 200-300 lines of code.

As a rule of thumb, once a file draws near 400 lines (barring long constants or comments), start considering how to refactor into smaller pieces.

### 1.7 Privacy and Security by Default \[5/5]

Treat every design decision as if a privacy-conscious user is reading the code.

- Collect the minimum data needed to do the job. If a feature works without storing user data, don't store it.
- Default to anonymous when authentication is optional.
- Never log secrets, PII, or full request bodies. Redact tokens and identifiers in error reports.
- Third-party integrations are opt-in for the user, not opt-out. No analytics that fingerprint, no third-party trackers, no surprise telemetry.
- Prefer client-side processing when feasible. See also Run Lean.

When privacy and another goal conflict, document the tradeoff in code or commit message, and default toward more private.

### 1.8 Run Lean \[4/5]

klyft runs on someone's small server next to the thing it manages. The scarce resource is not our compute, it is the upstream API we are pointed at and the patience of whoever has to operate this.

- **No database.** The upstream API is the only source of truth. If a feature needs persistence, that is a design smell to raise, not a schema to add.
- **No background jobs.** The only recurring work is polling an in-flight run and a view's refresh tick, both of which stop on their own.
- **Do not hammer the upstream.** Prefer one request returning everything over many small ones. Views poll only when their config asks. Recompute only the blocks whose dependencies actually changed.
- **Keep the binary a binary.** No cgo, no runtime dependencies, no assets fetched at startup. Everything embeds.
- **Dependencies earn their place.** Each one is something a self-hoster inherits. Prefer the standard library.

Note the deliberate exception: work does **not** move to the client. All evaluation is server-side by design, so there is exactly one expression engine and one source of truth. See section 0.

Compromises are fine when UX or correctness demands them. When you trade away efficiency, flag it in the commit message or a comment so we know what got compromised.

---

## 2. Tooling & Libraries

### 2.1 Universal Flow \[5/5]

For every tool or library category, follow this decision flow:

1. **Check** if the project already uses something for this purpose
2. **If yes**, follow its existing conventions exactly
3. **If no**, recommend a specific default (listed below) and ask before adding it
4. **Never** reinvent what already exists in the project's dependencies

### 2.2 Component Library (default: shadcn/ui) \[5/5]

Before building ANY custom component, always check if the project's component library already provides it. Only build custom if it genuinely doesn't exist.

**If no component library exists:** Recommend shadcn/ui. It provides unstyled, composable primitives that you own and can customize.

**Flow:**

1. Need a dialog? Check shadcn/ui (or whatever library the project uses) first.
2. It exists? Use it. Follow its patterns. Don't wrap it unnecessarily.
3. It doesn't exist? Build a reusable component following the same patterns the library uses.

### 2.3 Styling (default: Tailwind CSS) \[4/5]

If the project uses Tailwind, follow its conventions. If using something else (CSS modules, styled-components, etc.), follow that system's patterns.

**If no styling system exists:** Recommend Tailwind CSS. Use theme tokens, not raw color values.

**Tailwind-specific conventions (when applicable):**

- Use the spacing scale (multiples of the base unit), don't use arbitrary values like `m-[17px]`
- Use theme tokens (`bg-primary`, `text-muted-foreground`) instead of raw colors (`bg-blue-500`)
- Specify transition properties (`transition-colors`) instead of `transition-all`

### 2.4 Icons (default: Lucide) \[4/5]

If the project has an icon library, use it. Never write SVG markup directly; always use icon components.

**If no icon library exists:** Recommend Lucide. If an icon doesn't exist in the library, create a reusable component rather than inlining SVG.

### 2.5 Internationalization (default: ParaglideJS) \[4/5]

If an i18n system already exists, use it the way it already gets used. Never hardcode user-facing strings if i18n is set up.

**If no i18n system exists:** Recommend ParaglideJS and use these conventions:

**Key Naming Convention:**

Structure: `{scope}_{feature}_{element}_{modifier}`

| Part         | Description              | Examples                                                                        |
| ------------ | ------------------------ | ------------------------------------------------------------------------------- |
| **scope**    | Top-level section        | `auth`, `editor`, `settings`, `dashboard`, `common`                             |
| **feature**  | Specific feature/page    | `unlock`, `signin`, `profile`, `document`, `sidebar`                            |
| **element**  | UI element type          | `button`, `input`, `label`, `title`, `description`, `error`, `success`, `toast` |
| **modifier** | Variant/state (optional) | `primary`, `secondary`, `loading`, `empty`, `incorrect`, `placeholder`          |

**Examples:**

```
auth_unlock_title                    - "Welcome back"
auth_unlock_button_primary           - "Unlock"
auth_unlock_error_incorrect          - "Incorrect password"
common_button_save                   - "Save"
common_button_cancel                 - "Cancel"
common_error_network                 - "Network error. Please try again."
editor_document_title_placeholder    - "Untitled"
```

**Rules:**

- For reusable text (Save, Cancel, Delete), use `common_*` prefix
- Keys are deterministic: following the pattern, you know exactly what the key should be
- Related keys group alphabetically for easy scanning

### 2.6 Framework-Specific Conventions \[3/5]

Use the frontend framework's standard practices. Some specifics:

**SvelteKit:**

- Use `$lib` for imports from the lib directory
- Use Svelte transitions (`slide`, `fade`) for enter/exit animations
- Prefer reactive declarations (`$:` / `$derived`) over manual watchers
- Use SvelteKit's form actions for form handling when appropriate

**React:**

- Prefer functional components with hooks
- Use the framework's state management patterns (useState, useReducer, context)
- Avoid prop drilling; use composition or context

**General:**

- Follow whatever patterns are already established in the codebase
- Don't introduce a new pattern when an equivalent one already exists

### 2.7 Testing (default: the project's existing test runner) \[3/5]

If the project has a test runner set up, use it. Follow its conventions for file location, naming, and assertion style.

**If no test runner exists:** ask before adding one. Don't introduce a testing framework as a side effect of writing one test.

**What to test:**

- Important behavior that's easy to test: parsers, format converters, validators, pure data transforms.
- Non-obvious edge cases (off-by-one, boundary conditions, error paths).
- Contracts consumers rely on (public API shapes, file formats, schemas).

**What NOT to test:**

- Trivial getters/setters and pass-through wrappers.
- Framework or library code (don't test that the framework works).
- Implementation details that would change with normal refactors.
- The same thing in five places.

Each test exists for a specific reason. Quality over quantity: a few sharp tests beat a hundred shallow ones. Coverage is not the goal; confidence in the parts that need it is.

---

## 3. Code Quality

### 3.1 Write Useful Comments \[4/5]

Comments that explain **why** are invaluable. Comments that explain **what** are nice but secondary.

**Not very useful:**

```ts
// Set default tabindex.
if (!this.getAttribute("tabindex")) {
  this.setAttribute("tabindex", "-1");
}
```

**Much more useful:**

```ts
// Unless the user specifies so, the element should not be a tab stop.
// This is necessary because the framework might add a tabindex to anything
// with a model binding.
if (!this.getAttribute("tabindex")) {
  this.setAttribute("tabindex", "-1");
}
```

### 3.2 Naming \[4/5]

- Prefer full words over abbreviations
- Prefer exact names over short names (`labelPosition` > `align`)
- Use `is` and `has` prefixes for boolean properties/methods
- Method names should describe the action performed, not when it's called (`openDialog()` > `handleClick()`)
- Class names should capture what the code does, not how it is used (`UniqueSelectionDispatcher` > `RadioService`)

### 3.3 TypeScript Practices \[4/5]

- Avoid `any` where possible. Consider generics when tempted to use `any`.
- All public API types must be explicitly specified.
- Use JsDoc-style comments for descriptions on classes, members, etc.
- Use `//` comments for explanations and background info.
- Boolean properties: use "Whether..." phrasing in docs (`/** Whether the button is disabled. */`)

### 3.4 Boolean Arguments \[3/5]

Avoid boolean arguments that mean "do something extra." Prefer separate functions.

```ts
// Avoid
function getTargetElement(createIfNotFound = false) { ... }

// Prefer
function getExistingTargetElement() { ... }
function createTargetElement() { ... }
```

### 3.5 Prefer Modern Syntax \[3/5]

- Use `for...of` instead of `forEach` for multi-line operations
- Use nullish coalescing (`??`) and optional chaining (`?.`) to shorten code
- Use `const` by default, `let` when reassignment is needed, never `var`

### 3.6 Try-Catch \[3/5]

Avoid `try-catch` blocks. Prefer preventing errors from being thrown in the first place. When unavoidable, include a comment explaining the specific error being caught and why it cannot be prevented.

### 3.7 Event Naming \[3/5]

Use `before` prefix for events that fire before an action (e.g. `beforeopen` and `open`).

### 3.8 Don't Use Regex \[4/5]

Avoid regular expressions outside of ad-hoc command-line use. Regex is hard to read, hard to maintain, almost always subtly wrong, and brittle in ways that bite in production months later.

Typical disasters: parsing email or IP addresses, replacing build-time tokens, rolling your own string interpolations, validating names, parsing phone numbers, validating street numbers, enforcing a zip code globally, searching in a database via a live query, parsing a date or a time.

**Prefer instead:**

- String operations: `startsWith`, `endsWith`, `includes`, `split`, character-by-character iteration.
- Proper parsers: `URL` constructor for URLs, `Date.parse` for dates, dedicated libraries for emails / phones / locales / time zones.
- Typed schemas: Zod or similar for input validation at API boundaries.

If you genuinely need a regex (rare: tokenizers, syntax highlighters, some path matchers), comment it heavily and link a test that pins the exact inputs and expected outputs. Default position: there is a simpler tool.

---

## 4. Spacing System

### 4.1 Base Grid \[5/5]

All spacing uses multiples of a base unit (8px recommended). This creates visual rhythm and consistency.

**Scale (with Tailwind equivalents):**

```
4px   (space-1)   - Tight spacing, rare use
8px   (space-2)   - Minimal gaps, icon+text
12px  (space-3)   - Compact spacing
16px  (space-4)   - Standard spacing (DEFAULT)
20px  (space-5)   - Form field spacing
24px  (space-6)   - Section spacing, card padding
32px  (space-8)   - Major section separation (DEFAULT for sections)
40px  (space-10)  - Large gaps
48px  (space-12)  - Hero spacing
```

### 4.2 Spacing Defaults \[5/5]

**Gap (between items):**

- 8px - Icon + text, tightly related items
- 16px - Standard spacing (DEFAULT)
- 24px - Loose spacing
- 32px - Section separation

**Padding (inside elements):**

- 8px - Dense UI, badges, small buttons
- 16px - Standard padding
- 24px - Cards, modals, panels (DEFAULT for cards)
- 32px - Large containers, page content

**Vertical spacing:**

- 8px - Label + input pairs
- 16px - Component groups
- 20px - Form field groups (DEFAULT for forms)
- 24px - Card sections
- 32px - Major page sections (DEFAULT for sections)

### 4.3 Internal <= External Rule \[4/5]

Spacing inside an element should be less than or equal to spacing outside it. This creates clear visual grouping.

**Correct:** Card has 24px internal padding, 24px gap between cards. Internal content has 16px spacing (16px < 24px).

**Incorrect:** 8px between cards but 32px inside them. Elements feel disconnected from their containers.

---

## 5. Typography

### 5.1 Size Hierarchy \[4/5]

```
12px (text-xs)   - Captions, timestamps, metadata
14px (text-sm)   - UI labels, secondary content (DEFAULT for UI)
16px (text-base) - Body text, paragraphs (DEFAULT for body)
18px (text-lg)   - Emphasized text, lead paragraphs
20px (text-xl)   - Small headings (H4)
24px (text-2xl)  - Section headings (H3)
30px (text-3xl)  - Page headings (H2) (DEFAULT for headings)
36px (text-4xl)  - Hero headings (H1)
```

### 5.2 Font Weights \[4/5]

Limit to 3 weights for visual clarity:

```
400 (normal)     - Body text, descriptions
500 (medium)     - Emphasized text, UI labels
600 (semibold)   - Headings, important actions (DEFAULT for headings)
```

Avoid 300 (light) and 700 (bold) unless absolutely necessary.

### 5.3 Line Height \[3/5]

```
1.25  (tight)    - Headings, large text (DEFAULT for headings)
1.375 (snug)     - Subheadings
1.5   (normal)   - Body text (DEFAULT for body)
1.625 (relaxed)  - Long-form content
```

### 5.4 Letter Spacing \[3/5]

```
-0.025em (tight)  - Large headings (24px and above)
0        (normal) - Default
0.025em  (wide)   - Small caps, labels (12px uppercase)
```

### 5.5 Font Choice \[3/5]

Choose fonts intentionally based on the project's purpose and tone. Don't default to whatever comes to mind first. Consider pairing a display font with a body font that complement each other.

### 5.6 Standard Patterns \[4/5]

```
Page heading:      text-3xl, font-semibold, tracking-tight, leading-tight
Section heading:   text-2xl, font-semibold, tracking-tight, leading-tight
Card title:        text-lg, font-medium, leading-snug
UI label:          text-sm, font-medium
Body text:         text-base, leading-normal
Secondary text:    text-sm, muted color
Caption/metadata:  text-xs, muted color
```

---

## 6. Colors & Theme

### 6.1 Never Hardcode Colors \[5/5]

Always use theme tokens. Never use color utilities or hex values directly.

**Correct:** `bg-card`, `text-foreground`, `border-destructive`

**Incorrect:** `bg-gray-100`, `text-gray-700`, `bg-[#f5f5f5]`

Theme tokens automatically adapt to light/dark mode.

### 6.2 Semantic Color Usage \[5/5]

**Backgrounds:**

```
background       - Main app background
card             - Elevated surfaces (cards, modals, panels)
muted            - Subtle backgrounds, disabled states
accent           - Hover states, highlighted areas
primary          - Primary action buttons
destructive      - Destructive actions, error states
```

**Text:**

```
foreground           - Primary text (DEFAULT)
muted-foreground     - Secondary text, hints, placeholders
primary              - Accent text, links
destructive          - Error messages
primary-foreground   - Text on primary background
```

**Borders:**

```
border           - Default borders
input            - Form inputs
primary          - Focused/active elements
destructive      - Error states
```

### 6.3 Status Colors \[4/5]

For status indicators, always provide both light and dark mode variants:

- **Success**: Green tones
- **Warning**: Yellow/amber tones
- **Error**: Use the destructive token
- **Info**: Use the primary token

### 6.4 No Gradients \[4/5]

Use flat, solid colors only. Gradients add visual noise without functional benefit.

### 6.5 Shadows \[3/5]

Use shadows sparingly and only for elevation hierarchy:

- **Dropdowns/popovers**: Medium shadow
- **Modals**: Large shadow
- **Floating elements** (FABs, toasts): Medium shadow
- **Cards**: No shadow, use borders instead
- **Buttons**: No shadow

---

## 7. Components

### 7.1 Check Before You Build \[5/5]

Before creating any component:

1. Check if the project's component library (e.g. shadcn/ui) already provides it
2. If yes, use it. Follow its patterns.
3. If no, build a reusable component following the same patterns the library uses

Never wrap a library component unnecessarily. Never duplicate functionality that already exists.

### 7.2 Button & Input Heights \[4/5]

```
32px (h-8)  - Small/compact (table actions, inline buttons)
40px (h-10) - Default (most buttons and inputs)
44px (h-11) - Large/prominent (primary CTAs, auth forms)
```

### 7.3 Icon Sizes \[4/5]

```
12px (h-3 w-3) - Inline with small text
16px (h-4 w-4) - Standard UI icons (DEFAULT)
20px (h-5 w-5) - Larger UI elements, sidebar icons
24px (h-6 w-6) - Hero icons, emphasis
```

**Icon + text pattern:** Always use a flex container with a small gap (8px).

### 7.4 Cards & Panels \[4/5]

**Standard card:** Rounded corners (8px), border, card background, 24px padding.

**Border radius scale:**

```
2px  - Small elements, tags
6px  - Buttons, inputs (DEFAULT for small elements)
8px  - Cards, panels (DEFAULT for cards)
12px - Large modals, hero sections
```

### 7.5 Container Widths \[4/5]

```
384px  - Auth forms, narrow dialogs
448px  - Standard forms
512px  - Wide forms
672px  - Reading content
896px  - Wide content areas
```

### 7.6 Prefer Composition Over Wrapping \[3/5]

Instead of wrapping other elements or forwarding props down, prefer slots/children for content projection. Let consumers provide content directly rather than passing it through layers of props.

### 7.7 Separate Variants Into Separate Components \[3/5]

If a component has fundamentally different variants, prefer separate components over a single component with mode switches. Extension/composition is cheap and improves readability.

---

## 8. Animation & Motion

### 8.1 Organic Easing \[4/5]

Use easing curves with slight overshoot for spatial animations. This creates a natural, "alive" feel.

**For position/transform changes:**

```css
transition-timing-function: cubic-bezier(0.34, 1.56, 0.64, 1);
```

The overshoot (1.56 exceeds 1.0) makes the element go slightly past its target and settle back, mimicking real-world physics.

**For color/opacity changes:** Standard ease is fine, no overshoot needed.

### 8.2 Duration Hierarchy \[4/5]

```
75ms   - Instant feedback (button press)
150ms  - Quick transitions (color, opacity) (DEFAULT for colors)
200ms  - Standard transitions (transforms, scale) (DEFAULT for transforms)
300ms  - Layout changes, spatial movement (DEFAULT for position)
400ms+ - Large/complex animations (use sparingly)
```

### 8.3 What to Animate \[3/5]

**Always animate:**

- Hover state changes (color, background)
- Focus indicators
- Modal/dropdown open/close
- Drag operations
- State transitions (expanded/collapsed)

**Consider animating:**

- List item additions/removals
- Tab switches
- Loading skeleton shimmer

**Never animate:**

- Initial page load (content should appear ready)
- User input (typing, clicking)
- Error states (should appear instantly)
- Critical information

### 8.4 Subtle Delight \[3/5]

Playful design works when it enhances without distracting. Delight is the icing on the cake, it comes after functional, reliable, and usable.

**Where it works:** Transitions, success moments, empty states, loading states, drag and drop.

**Where to avoid it:** Error states, destructive confirmations, core editing/writing, frequently repeated actions.

**Rules:**

- Under 500ms, anything longer interrupts
- Every animation has a reason to exist
- Power users shouldn't be slowed down
- Match the emotional moment (don't celebrate errors)

---

## 9. Responsive Design

### 9.1 Desktop-First, Mobile-Aware \[3/5]

Primary target is desktop. Mobile should work but is lower priority unless specified otherwise.

**Breakpoints:**

```
640px  (sm)  - Small tablets
768px  (md)  - Tablets
1024px (lg)  - Small desktops
1280px (xl)  - Standard desktops
1536px (2xl) - Large screens
```

### 9.2 Touch Targets \[4/5]

Interactive elements must be at least 44x44px on touch devices.

### 9.3 Responsive Patterns \[3/5]

- Stack on mobile, row on desktop
- Full width on mobile, constrained on desktop
- Adjust padding for screen size

---

## 10. UX Patterns

### 10.1 Feedback States \[5/5]

Every action must have immediate, visible feedback.

**Loading:** Disable the trigger, show a spinner or loading text, indicate progress.

**Success:** Brief, non-blocking confirmation (toast or inline message).

**Error:** Appear instantly (no animation delay), specific and actionable message, placed near the source.

### 10.2 Empty States \[4/5]

Empty states should guide users toward action, not just state "nothing here."

**Structure:**

1. An icon (muted, not prominent)
2. Brief title explaining the state
3. Short description with next step
4. Primary action button when applicable

### 10.3 Form Validation \[4/5]

**When to validate:**

- On blur for individual fields
- On submit for the whole form
- Real-time only for specific cases (password strength)

**Error messages must:**

- Be specific ("Email must include @" not "Invalid email")
- Appear immediately below the field
- Not shift layout unexpectedly (reserve space or use transitions)

### 10.4 User Control \[4/5]

Users must always be able to escape, undo, or go back.

**Escape hatches:**

- Escape key closes modals/dropdowns
- Click outside closes popups
- Cancel button on forms
- Back navigation works

**Destructive actions:**

- Reversible: Provide undo (toast with undo button)
- Irreversible: Require confirmation dialog with clear consequences

### 10.5 Progressive Disclosure \[4/5]

Show only what's needed. Hide complexity until the user asks for it.

- Collapsible sections for advanced options
- "Show more" for long lists
- Tooltips for explanations
- Modals for detailed settings

### 10.6 Micro-copy \[4/5]

**Button labels:** Use verbs. Be specific when context is unclear ("Save Document" not just "Save"). Match the severity ("Delete" for destructive, "Remove" for reversible).

**Error messages:** Explain what happened and how to fix it. Don't blame the user.

**Placeholder text:** Show format examples ("<name@example.com>"). Don't repeat the label. Don't use as the only label.

**Confirmation dialogs:** Title states what will happen. Description states consequences. Actions use clear verb labels.

### 10.7 Reduce Cognitive Load \[3/5]

- Limit ungrouped options to 3-5 items (Hick's Law)
- Break long lists into groups
- Don't show more than 7 ungrouped items at once (Miller's Law)
- Provide sensible defaults
- Use progressive disclosure for advanced options

---

## 11. Interaction & States

### 11.1 Hover \[4/5]

All interactive elements need hover feedback. Use color/background transitions (150ms).

For accessibility, the visual highlight must not be reduced to color alone. Include cursor change, translation, or other effects that are understandable for visually impaired users.

### 11.2 Focus \[5/5]

Focus indicators must be visible for keyboard navigation. Use a visible ring on `:focus-visible`. Never remove focus outlines.

### 11.3 Active/Pressed \[3/5]

Provide visual feedback on press (scale down slightly or darken).

### 11.4 Disabled \[4/5]

- Reduce opacity
- Change cursor to not-allowed
- Prevent keyboard and mouse interaction
- Consider keeping pointer events to allow tooltips explaining why it's disabled

### 11.5 Checked \[3/5]

For form elements (radio, checkbox), visually indicate the checked state clearly. Indeterminate is a sub-state of this.

### 11.6 Readonly \[3/5]

Must be accessible via keyboard and mouse, but content/selection cannot be changed. Visually distinguish from editable and disabled states.

### 11.7 Error \[4/5]

Visually and textually indicate the error state. Use the destructive color token. Place error messages near the source.

---

## 12. Accessibility

### 12.1 ARIA Labels \[4/5]

Icon-only buttons must have labels (`aria-label`). Provide context for screen readers on any element where the visual meaning isn't conveyed through text.

### 12.2 Form Labels \[4/5]

All inputs must have associated labels. Use `aria-describedby` for supplementary help text.

### 12.3 Semantic HTML \[4/5]

Use semantic elements: `nav`, `main`, `article`, `aside`, `header`, `footer`, `button`, `a`.

Never use `div` or `span` with click handlers as interactive elements.

### 12.4 Color Contrast \[4/5]

Minimum contrast ratios (WCAG AA):

- Normal text: 4.5:1
- Large text (18px+): 3:1
- UI components: 3:1

### 12.5 Keyboard Support \[3/5]

All functionality should be accessible via keyboard:

- Tab / Shift+Tab navigates between elements
- Enter / Space activates buttons and links
- Escape closes modals and cancels actions
- Arrow keys navigate within components (menus, tabs)

For custom interactive elements, add `role`, `tabindex`, and keyboard event handlers.

### 12.6 Windows High-Contrast Mode \[2/5]

Support forced-colors mode. Add explicit borders in high-contrast mode for elements that rely on background color alone for visibility. Low effort, big impact for low-vision users.

---

## 13. CSS Practices

### 13.1 Use CSS Variables \[4/5]

Use CSS variables wherever possible. Define rules once with CSS variables and change them conditionally rather than rewriting rules.

Define component-level CSS variables in the component's root, and change them via modifiers or media queries.

### 13.2 Use Existing Design Tokens \[4/5]

If the project provides global design tokens or CSS variables, use them. Don't define new variables for things that already exist. If a token is missing, flag it.

### 13.3 Lowest Specificity Possible \[4/5]

Prioritize lower specificity. Most style definitions should be a single class plus necessary state modifiers. Avoid nesting for the sake of organization.

**Avoid:**

```css
.calendar .month .date.selected {
  font-weight: bold;
}
```

**Prefer:**

```css
.calendar-date.selected {
  font-weight: bold;
}
```

### 13.4 No Margin on Root/Host Elements \[4/5]

The consumer of a component should decide its external spacing. Never set margin on the outermost element of a component.

### 13.5 Prefer Styling Inner Elements \[3/5]

To avoid unwanted style overrides from outside, encapsulate styles on inner elements. Expose CSS variables as the public styling API.

### 13.6 Avoid SCSS & Concatenation \[3/5]

Don't use `&` rule concatenation in SCSS. It hurts readability and makes selectors harder to search for.

```scss
// Avoid
.divider {
  &--negative { ... }
}

// Prefer
.divider--negative { ... }
```

### 13.7 Be Cautious With display: flex on Outermost Elements \[3/5]

Flex baseline calculation differs from other display values, making alignment with standard elements difficult. Component root elements should prefer block or inline-block.

---

## 14. Anti-Patterns

### Things to Never Do

**\[5/5] Missing loading states:**
Never leave an async action without visible feedback.

**\[5/5] No error handling:**
Never silently swallow errors. Always provide a catch path and display errors to the user.

**\[5/5] Hardcoded colors:**
Never use raw color values. Always use theme tokens.

**\[5/5] Hardcoded user-facing strings (when i18n exists):**
If the project has an i18n system, every user-facing string must go through it.

**\[4/5] Removed focus outlines:**
Never remove focus outlines. This breaks keyboard accessibility.

**\[4/5] Inline SVG instead of icon components:**
Never write SVG markup directly. Use the project's icon library.

**\[4/5] Gradients:**
No gradients. Flat, solid colors only.

**\[4/5] Layout shift on state change:**
Error messages and dynamic content appearing should not push other content around. Use transitions or reserve space.

**\[4/5] Inconsistent spacing:**
Don't mix spacing systems. Stick to the base grid. No arbitrary pixel values.

**\[3/5] Overusing animations:**
Not everything needs to animate. Be purposeful.

**\[3/5] Using transition-all:**
Specify which properties animate. `transition-all` has performance cost and causes unintended animations.

---

## Review Checklist

Before considering frontend work complete:

- [ ] Every element serves a purpose (no decorative extras)
- [ ] Checked component library before building custom
- [ ] Spacing follows the base grid
- [ ] No hardcoded colors (theme tokens only)
- [ ] No gradients (flat colors only)
- [ ] User-facing strings use i18n (if set up)
- [ ] Icons use the project's icon library (no inline SVG)
- [ ] Correct component sizes (standard button/input heights)
- [ ] Loading state implemented for async actions
- [ ] Error state implemented and visible
- [ ] Hover states on interactive elements
- [ ] Focus states visible (no outline removal)
- [ ] Keyboard accessible
- [ ] ARIA labels on icon-only buttons
- [ ] Matches existing patterns in the codebase
