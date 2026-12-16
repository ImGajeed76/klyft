// Checks klyft's docs with docolin's own docomd parser, so a doco that parses
// into the wrong shape fails here rather than being noticed by eye.
//
// The parser under docomd/ is a verbatim snapshot of docolin's, not a second
// implementation: see SOURCE.md for the commit and how to refresh it. Everything
// below is klyft's, and only asks the parsed tree questions.
//
// A check is added only once it has been watched fail against a planted
// example of its own defect.

import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { fromMarkdown } from "mdast-util-from-markdown";
import { gfm } from "micromark-extension-gfm";
import { gfmFromMarkdown } from "mdast-util-gfm";
import { admonitionSyntax, admonitionFromMarkdown, tabSyntax, tabFromMarkdown } from "./docomd/index.ts";
import { remarkTabGroup } from "./docomd/tab-group.ts";
import { remarkTree } from "./docomd/tree.ts";
import { remarkChart } from "./docomd/chart.ts";
import { remarkAttrList, remarkBlockAttrList } from "./docomd/attr-list.ts";

const DOCS = join(import.meta.dir, "..", "..", "docs");

// The admonition types docolin draws. Anything else renders as a neutral note
// with the word capitalised, which looks deliberate and is not.
const TYPES = new Set([
  "note", "info", "tip", "check", "warning", "danger",
  "steps", "cards", "accordion", "output", "diff",
]);

// A body must begin with a list, or the block draws empty.
const NEEDS_LIST = new Set(["steps", "cards", "accordion"]);

type Problem = { file: string; line: number; msg: string };

function parse(src: string) {
  const tree = fromMarkdown(src, {
    extensions: [gfm(), admonitionSyntax, tabSyntax],
    mdastExtensions: [gfmFromMarkdown(), admonitionFromMarkdown(), tabFromMarkdown()],
  });
  // docolin's own transforms, in the order createMarkdownRenderer runs them, so
  // the tree asked below is the tree the page is built from. The order matters:
  // blockAttrList after tree, or it consumes the `{ .tree }` marker before tree
  // can promote the list it belongs to.
  remarkTabGroup()(tree);
  remarkAttrList()(tree);
  remarkChart()(tree);
  remarkTree()(tree);
  remarkBlockAttrList()(tree);
  return tree;
}

function markdownFiles(dir: string): string[] {
  const out: string[] = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) out.push(...markdownFiles(p));
    else if (name.endsWith(".md")) out.push(p);
  }
  return out.sort();
}

// Frontmatter is not docomd, so it is sliced off rather than parsed.
function body(src: string): { text: string; offset: number } {
  if (!src.startsWith("---")) return { text: src, offset: 0 };
  const end = src.indexOf("\n---", 3);
  if (end < 0) return { text: src, offset: 0 };
  const cut = src.indexOf("\n", end + 1) + 1;
  return { text: src.slice(cut), offset: src.slice(0, cut).split("\n").length - 1 };
}

// quoted pulls the value out of `key="…"` in a code fence's meta, or null.
// A string scan rather than a pattern, which is this repo's default.
function quoted(meta: string, key: string): string | null {
  const at = meta.indexOf(key);
  if (at < 0) return null;
  const open = meta.indexOf('"', at + key.length);
  if (open < 0) return null;
  const close = meta.indexOf('"', open + 1);
  return close < 0 ? null : meta.slice(open + 1, close);
}

function check(file: string, src: string): Problem[] {
  const found: Problem[] = [];
  const { text, offset } = body(src);
  const tree = parse(text);
  const at = (n: any) => (n.position?.start.line ?? 0) + offset;

  const walk = (node: any) => {
    // A set with one tab means the run was flushed by a sibling at column zero:
    // the author wrote a choice and the reader gets a lone tab bar.
    if (node.type === "docoTabbedSet" && node.children?.length === 1) {
      found.push({ file, line: at(node.children[0]), msg: "a tab set has one tab, so something at column zero split the run" });
    }
    if (node.type === "admonition") {
      if (!TYPES.has(node.atype)) {
        found.push({ file, line: at(node), msg: `unknown callout type ${JSON.stringify(node.atype)}` });
      }
      // Extra prose or a missing side leaves readers with plain blocks.
      // The diff viewer uses the first fence's language for both sides.
      if (node.atype === "diff") {
        const [before, after] = node.children;
        if (node.children.length !== 2 || before.type !== "code" || after.type !== "code") {
          found.push({ file, line: at(node), msg: "a diff needs exactly two code blocks" });
        } else if (before.lang !== after.lang) {
          found.push({ file, line: at(node), msg: "both sides of a diff need the same language" });
        }
      }
      if (NEEDS_LIST.has(node.atype) && node.children?.[0]?.type !== "list") {
        found.push({ file, line: at(node), msg: `a ${node.atype} block whose body is not a list draws empty` });
      }
      if (node.children?.length === 0) {
        found.push({ file, line: at(node), msg: "a callout with no body, so its content is not indented under it" });
      }
    }
    // The label parser slices between the first two quotes, so an escaped one
    // truncates the label rather than appearing in it.
    if (node.type === "docoTab" && typeof node.label === "string" && node.label.endsWith("\\")) {
      found.push({ file, line: at(node), msg: `tab label ${JSON.stringify(node.label)} was truncated at an escaped quote` });
    }
    // hl_lines counts the fence's content from 1. Nothing complains when it
    // points past the end or at a blank line, so an edit that adds or removes
    // a line leaves the bars silently pointing at the wrong thing.
    if (node.type === "code" && typeof node.meta === "string") {
      const spec = quoted(node.meta, "hl_lines=");
      if (spec !== null) {
        const lines = String(node.value ?? "").split("\n");
        for (const part of spec.trim().split(" ").filter(Boolean)) {
          const n = Number(part);
          // A range or comma form is not something docolin reads, and Number()
          // turns it into NaN, which would slip past every test below.
          if (!Number.isInteger(n) || n < 1) {
            found.push({ file, line: at(node), msg: `hl_lines has ${JSON.stringify(part)}, which is not a line number` });
            continue;
          }
          if (n > lines.length) {
            found.push({ file, line: at(node), msg: `hl_lines has ${n}, but the block has ${lines.length} lines` });
          } else if (lines[n - 1].trim() === "") {
            found.push({ file, line: at(node), msg: `hl_lines has ${n}, which is a blank line` });
          }
        }
      }
    }
    for (const kid of node.children ?? []) walk(kid);
  };
  for (const node of tree.children as any[]) walk(node);

  return found;
}

const files = markdownFiles(DOCS);
const problems = files.flatMap((p) =>
  check(relative(join(import.meta.dir, "..", ".."), p), readFileSync(p, "utf8")),
);

for (const p of problems) console.error(`${p.file}:${p.line}  ${p.msg}`);
console.error(
  problems.length === 0
    ? `docomd: ${files.length} files, no problems`
    : `docomd: ${problems.length} problems`,
);
process.exit(problems.length === 0 ? 0 : 1);
