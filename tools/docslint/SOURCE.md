# docomd/

A verbatim snapshot of docolin's docomd parser, taken from
`~/Coding/docolin/src/lib/markdown/docomd/` at commit `37ad316`.

Not a fork and not a reimplementation. klyft's docs are written in docomd, and
the only way to know a doco parses into the shape its author meant is to parse
it the way docolin does. Writing a second parser would give two grammars that
agree until they do not, and the one that is wrong would be klyft's.

Nothing here is edited. The test files are the only omission, since they test
docolin rather than klyft. To refresh:

    cp ~/Coding/docolin/src/lib/markdown/docomd/*.ts tools/docslint/docomd/
    rm tools/docslint/docomd/*.test.ts

Then run `make lint-docs` and update the commit above. If docomd has grown
syntax this snapshot does not know, the check says so rather than passing
quietly: an unknown construct does not parse into the node the check expects.
