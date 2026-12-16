package config

import "testing"

func TestAuthoringErrors(t *testing.T) {
	for _, tc := range []struct{ name, file, source, want string }{
		{"reserved", "forms", "[[element]]\ntype='text'\nname='global'", "reserved name"},
		{"collision", "views", "[constants]\nx=1\n[[request]]\n[request.send]\npath='/x'\n[request.output]\nx='{{ response }}'", "overwrites local constant"},
		{"immutable data", "requests", "[constants]\nx=[{a='{{ 1 }}'}]\n[send]\npath='/x'", "cannot contain expressions"},
		{"undeclared global", "forms", "[[compute]]\nx='{{ global.missing }}'", "unknown global constant"},
		{"forward compute", "views", "[[compute]]\nx='{{ y }}'\ny=1", `reads "y"`},
		{"forward default", "requests", "[input]\nz={default='{{ a }}'}\na={}\n[send]\npath='/x'", `reads "a"`},
		{"duplicate export", "forms", "export=['x']\n[output]\nx='a'", "more than once"},
		{"duplicate pass", "views", "[[request]]\nuse='r'\npass=['x','x']", "more than once"},
		{"overlap", "views", "[[request]]\nuse='r'\npass=['x']\ninput={x='value'}", "more than once"},
		{"mixed inline", "views", "[[request]]\nuse='r'\n[request.send]\npath='/x'", "inline request cannot"},
		{"mixed poll", "requests", "[send]\npath='/x'\n[poll]\nuse='r'\nuntil='{{ true }}'\n[poll.send]\npath='/y'", "inline poll cannot"},
		{"no poll", "requests", "[send]\npath='/x'\n[output]\nx='{{ poll.done }}'", `reads "poll"`},
		{"late step", "klyfts", "[[submit]]\nuse='r'\n[[step]]\nform='f'", "cannot follow submit"},
		{"hidden secret", "klyfts", "[review]\nLeaked='{{ copy }}'\n[[step]]\n[[step.element]]\ntype='secret'\nname='token'\n[[step.compute]]\ncopy='{{ token }}'", "carries a secret"},
		{"url secret", "views", "[[element]]\ntype='secret'\nname='token'\nurl=true", "secret in the URL"},
		{"duplicate key", "forms", "[[element]]\nname='size'\ntype='radio'\noptions=[{id=1},{id=1}]\noption_key='{{ option.id }}'", "duplicate option key"},
		{"bare row", "views", "[[widget]]\ntype='table'\nsource=[]\n[[widget.column]]\nvalue='{{ service }}'", `reads "service"`},
		{"unordered", "views", "element=[]", "write ordered blocks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{"klyft.toml": minimalGlobal, tc.file + "/unit.toml": tc.source}), tc.want)
		})
	}
}

func TestNamespaceReferencesStartAtRootUnlessRelative(t *testing.T) {
	files := map[string]string{
		"klyft.toml":             minimalGlobal,
		"requests/list.toml":     "[send]\npath='/root'\n[output]\nroot_items='{{ response }}'",
		"app/requests/list.toml": "[send]\npath='/local'\n[output]\nlocal_items='{{ response }}'",
		"app/views/demo.toml":    "[[request]]\nuse='list'\n[[request]]\nuse='./list'\n[[compute]]\nx='{{ root_items + local_items }}'",
	}
	wantNoErrors(t, loadAndValidate(t, files))
	delete(files, "app/requests/list.toml")
	wantError(t, loadAndValidate(t, files), `"app/list", which does not exist`)
}

func TestDerivedSecretsCannotCrossReviewOrResultBoundaries(t *testing.T) {
	files := map[string]string{
		"klyft.toml": minimalGlobal,
		"forms/copy.toml": `
export=["renamed"]
[input]
token={required=true}
[[compute]]
renamed="{{ token }}"
`,
		"klyfts/flow.toml": `
[[step]]
[[step.element]]
type="secret"
name="token"
[[step]]
form="copy"
pass=["token"]
[review]
Leaked="{{ renamed }}"
[[submit]]
[submit.send]
path="/call"
[submit.output]
echo="{{ renamed }}"
[meta]
Result="{{ echo }}"
`,
	}
	ds := loadAndValidate(t, files)
	wantError(t, ds, "review Leaked reads a value that carries a secret")
	wantError(t, ds, `meta "Result" reads "echo", which carries a secret`)
}

func TestOrderedBlocksCheckedInEveryStep(t *testing.T) {
	for _, tc := range []struct{ kind, inline, later string }{
		{"element", `[{type="text",name="first"}, {type="text",name="second",required=true}]`, "type='text'\nname='third'"},
		{"compute", `[{one=1}]`, "two=2"},
		{"request", `[{send={path="/one"}}, {send={path="/two"}}]`, "[step.request.send]\npath='/three'"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			files := map[string]string{
				"klyft.toml": minimalGlobal,
				"klyfts/run.toml": "[[step]]\n" + tc.kind + "=" + tc.inline +
					"\n[[step]]\n[[step." + tc.kind + "]]\n" + tc.later +
					"\n[[submit]]\n[submit.send]\npath='/start'",
			}
			wantError(t, loadAndValidate(t, files), "write ordered blocks as [[step."+tc.kind+"]]")
		})
	}
}

func TestOrderedBlocksCheckedInEveryWidgetAndColumn(t *testing.T) {
	const widget = "[[widget]]\ntype='table'\nsource=[{id=1}]\n"
	const actions = "[[widget.column]]\ntype='actions'\nlabel='Actions'\n"
	const button = "{label='Run', send={path='/x'}, meta={title='{{ missing }}'}}"
	for _, tc := range []struct{ kind, source string }{
		{"column", widget + "column=[{label='ID',value='{{ row.id }}'}, {type='button',label='Run',send={path='/x'},meta={title='{{ missing }}'}}]\n" +
			widget + "[[widget.column]]\nlabel='ID'\nvalue='{{ row.id }}'"},
		{"column.action", widget + actions + "action=[{label='Open', send={path='/a'}}, " + button + "]\n" +
			actions + "[[widget.column.action]]\nlabel='Start'\nsend={path='/b'}"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			files := map[string]string{"klyft.toml": minimalGlobal, "views/dashboard.toml": tc.source}
			wantError(t, loadAndValidate(t, files), "write ordered blocks as [[widget."+tc.kind+"]]")
		})
	}
}
