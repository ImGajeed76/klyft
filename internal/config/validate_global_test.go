package config

import "testing"

func TestFailedGlobalDecodeKeepsIndependentChecks(t *testing.T) {
	for _, global := range []string{"title = [", "title = 123"} {
		root := writeConfig(t, map[string]string{
			GlobalFile:               global,
			"requests/relative.toml": "[send]\npath = '/services/{{ global.id }}/{{ typo }}'\n",
			"requests/absolute.toml": "[send]\npath = 'https://example.test/services'\n[send.header]\nX-Key = '{{ credential.token }}'\n",
			"requests/dynamic.toml":  "[send]\npath = 'https://{{ typo }}/services'\ncredential = ['token']\n",
		})
		_, ds, err := LoadAndValidate(root)
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, ds, "not in scope")
		wantError(t, ds, "path chooses its host")
		if ds[0].File != GlobalFile || len(ds) != 4 {
			t.Errorf("expected one root error, two scope errors and dynamic host error, got %v", summaries(ds))
		}
	}
}

func TestDecodedGlobalWithUnknownKeyStillChecksReferences(t *testing.T) {
	root := writeConfig(t, map[string]string{
		GlobalFile:               "titel = 'demo'",
		"requests/relative.toml": "[send]\npath = '/services/{{ global.id }}'\n",
	})
	_, ds, err := LoadAndValidate(root)
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, ds, "unknown key")
	wantError(t, ds, "no base_url")
	wantError(t, ds, "unknown global constant")
}
