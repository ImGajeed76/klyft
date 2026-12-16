package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"time"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/eval"
)

// A button needs the row as it was drawn. Carry only the names read by
// the inline request, sealed for that destination and config generation.
// A reload invalidates outstanding buttons even if their IDs are reused.
type actionCodec struct {
	targets map[string]*config.Request
	seal    cipher.AEAD
}

func newActionCodec(cfg *config.Config) *actionCodec {
	key := make([]byte, 32)
	rand.Read(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &actionCodec{targets: cfg.InlineActions, seal: seal}
}

func (c *actionCodec) encode(target *config.Request, scope eval.Scope) (payload, disabledReason string) {
	if c.targets[target.ID] != target {
		return "", "Refresh the view to try again."
	}
	input := make(map[string]capturedValue, len(target.Captures))
	for name, fields := range target.Captures {
		input[name] = captureFields(scope[name], fields)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return "", "Action data is unavailable."
	}
	// The action posts just this field. Unpadded URL-safe base64 needs
	// no escaping in a form, so the size is known before sealing.
	if len("_inline=")+base64.RawURLEncoding.EncodedLen(len(raw)+c.seal.Overhead()) > maxFormBytes {
		return "", "Action data exceeds the 1 MiB limit."
	}
	sealed := c.seal.Seal(nil, nil, raw, []byte(target.ID))
	return base64.RawURLEncoding.EncodeToString(sealed), ""
}

func captureFields(value any, fields []string) capturedValue {
	object, ok := value.(map[string]any)
	if !ok || object == nil || fields == nil {
		return captureValue(value)
	}
	out := make(map[string]capturedValue, len(fields))
	for _, name := range fields {
		if item, found := object[name]; found {
			out[name] = captureValue(item)
		}
	}
	return capturedValue{Object: out}
}

// Dates, durations and integers lose their Expr types in untyped JSON.
// Keep data objects separate from type tags, including empty objects and lists.
type capturedValue struct {
	Scalar    any                      `json:"v,omitempty"`
	NativeInt *int                     `json:"n,omitempty"`
	Integer   *int64                   `json:"i,omitempty"`
	Unsigned  *uint64                  `json:"u,omitempty"`
	Date      *time.Time               `json:"t,omitempty"`
	Zone      string                   `json:"z,omitempty"`
	Duration  *time.Duration           `json:"d,omitempty"`
	Object    map[string]capturedValue `json:"o,omitzero"`
	List      capturedList             `json:"a,omitzero"`
	Groups    []capturedGroup          `json:"g,omitzero"`
}

// Expr's groupBy uses map[any][]any. JSON object keys would collapse
// distinct keys such as int(1), int64(1) and "1" into the same string.
type capturedGroup struct {
	Key   capturedValue `json:"k"`
	Items capturedList  `json:"a"`
}

type capturedList []capturedValue

func captureList(items []any) capturedList {
	out := make(capturedList, len(items))
	for i, item := range items {
		out[i] = captureValue(item)
	}
	return out
}

func (items capturedList) restore() []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item.restore()
	}
	return out
}

func captureValue(value any) capturedValue {
	switch v := value.(type) {
	case int:
		return capturedValue{NativeInt: &v}
	case int64:
		return capturedValue{Integer: &v}
	case uint64:
		return capturedValue{Unsigned: &v}
	case time.Time:
		return capturedValue{Date: &v, Zone: v.Location().String()}
	case time.Duration:
		return capturedValue{Duration: &v}
	case map[string]any:
		if v == nil {
			return capturedValue{}
		}
		out := make(map[string]capturedValue, len(v))
		for name, item := range v {
			out[name] = captureValue(item)
		}
		return capturedValue{Object: out}
	case map[any][]any:
		if v == nil {
			return capturedValue{}
		}
		groups := make([]capturedGroup, 0, len(v))
		for key, items := range v {
			groups = append(groups, capturedGroup{Key: captureValue(key), Items: captureList(items)})
		}
		return capturedValue{Groups: groups}
	default:
		if items, ok := eval.List(v); ok && items != nil {
			return capturedValue{List: captureList(items)}
		}
		return capturedValue{Scalar: v}
	}
}

func (v capturedValue) restore() any {
	switch {
	case v.NativeInt != nil:
		return *v.NativeInt
	case v.Integer != nil:
		return *v.Integer
	case v.Unsigned != nil:
		return *v.Unsigned
	case v.Date != nil:
		return v.restoreDate()
	case v.Duration != nil:
		return *v.Duration
	case v.Object != nil:
		out := make(map[string]any, len(v.Object))
		for name, item := range v.Object {
			out[name] = item.restore()
		}
		return out
	case v.List != nil:
		return v.List.restore()
	case v.Groups != nil:
		out := make(map[any][]any, len(v.Groups))
		for _, group := range v.Groups {
			out[group.Key.restore()] = group.Items.restore()
		}
		return out
	default:
		return v.Scalar
	}
}

// JSON carries the offset but loses the location used for formatting and
// calendar arithmetic. TOML local dates and parsed abbreviations use fixed zones.
func (v capturedValue) restoreDate() time.Time {
	if v.Date.Location().String() == v.Zone {
		return *v.Date
	}
	_, offset := v.Date.Zone()
	if v.Zone != "" {
		if loc, err := time.LoadLocation(v.Zone); err == nil {
			local := v.Date.In(loc)
			if _, candidate := local.Zone(); candidate == offset {
				return local
			}
		}
	}
	return v.Date.In(time.FixedZone(v.Zone, offset))
}

func (s *Server) handleInline(w http.ResponseWriter, r *http.Request) {
	g := s.live.current.Load()
	creds, ok := g.checkCredentials(r)
	if !ok {
		http.Error(w, "not unlocked", http.StatusUnauthorized)
		return
	}
	codec := g.actions
	id := r.PathValue("request")
	target := codec.targets[id]
	if target == nil || readForm(w, r) != nil {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	sealed, err := base64.RawURLEncoding.DecodeString(r.PostForm.Get("_inline"))
	if err != nil {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	raw, err := codec.seal.Open(nil, nil, sealed, []byte(id))
	var input map[string]capturedValue
	if err != nil || json.Unmarshal(raw, &input) != nil {
		http.Error(w, "Refresh the view before trying this action again.", http.StatusConflict)
		return
	}
	scope := make(eval.Scope, len(input))
	for name, value := range input {
		scope[name] = value.restore()
	}
	s.startAction(w, s.executorFrom(g, creds), target, scope)
}
