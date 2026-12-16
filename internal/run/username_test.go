package run

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

func TestTextCredentialsRemainMaskedInDiagnostics(t *testing.T) {
	const username = "staging"
	up := newUpstream(t, jsonHandler(http.StatusBadRequest, map[string]string{"message": "invalid for " + username}))
	global := &config.Global{Credential: []config.Credential{{
		Name: "username", Input: true, Type: "text", Attach: config.AttachHeader, Header: "X-User",
	}}}
	global.API.BaseURL = up.URL
	e := NewExecutor(global, eval.NewCache(), map[string]string{"username": username}, nil)
	r := decodeRequest(t, "[send]\npath='/fail'\n")
	res := e.Do(t.Context(), r, nil, nil)
	if res.Outcome != OutcomeFailed || strings.Contains(res.Message, username) || !strings.Contains(res.Message, "[redacted]") {
		t.Fatal("failure message did not mask the username")
	}
}
