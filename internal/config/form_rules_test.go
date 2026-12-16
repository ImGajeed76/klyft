package config

import "testing"

// Pins the five load-time refusals a form has, which reference/form.md now
// lists. A doc that names a guarantee klyft does not have is worse than silence.
func TestAFormsLoadTimeRefusals(t *testing.T) {
	for name, tc := range map[string]struct{ form, want string }{
		"two elements share a name": {
			"[[element]]\nname = \"a\"\ntype = \"text\"\n\n[[element]]\nname = \"a\"\ntype = \"text\"\n", "duplicate element name",
		},
		"a collecting element has no name": {
			"[[element]]\ntype = \"text\"\nlabel = \"A\"\n", "name",
		},
		"a select has no options": {
			"[[element]]\nname = \"a\"\ntype = \"select\"\nlabel = \"A\"\n", "options",
		},
		"object without key": {
			"[[element]]\nname = \"a\"\ntype = \"select\"\nlabel = \"A\"\noptions = [{id=1}]\n", "option_key",
		},
		"a validate rule sets nothing": {
			"[[element]]\nname = \"a\"\ntype = \"text\"\nlabel = \"A\"\n\n  [[element.validate]]\n  message = \"no\"\n", "nothing",
		},
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, loadAndValidate(t, map[string]string{
				"klyft.toml": minimalGlobal, "forms/f.toml": tc.form,
			}), tc.want)
		})
	}
}
