package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
)

// stepField is the hidden input naming which step the browser is on.
const stepField = "_step"

const confirmationField = "_confirmed"

const reviewField = "_review"

// Generated review and direct Run both need a reliable answer and, for
// a choice, a reliable display name. Custom review evaluates its own facts.
func decisionUnavailable(e *web.ElementView) bool {
	return e.AnswerUnavailable || e.SelectedLabelUnavailable()
}

func missingDecision(elements []web.ElementView) bool {
	for i := range elements {
		if decisionUnavailable(&elements[i]) {
			return true
		}
	}
	return false
}

func shownField(step int) string { return "_shown_" + strconv.Itoa(step) }

// A remembered answer can be posted by a hidden input. Record the identities
// of the controls actually drawn, independently of their posted values.
func displayID(elements []web.ElementView) string {
	var fields []byte
	for i := range elements {
		e := &elements[i]
		if e.Collects {
			fields = fmt.Appendf(fields, "%q %q %t\n", e.Field, e.Kind, e.Disabled)
		}
	}
	sum := sha256.Sum256(fields)
	return hex.EncodeToString(sum[:])
}

func (st klyftStep) shownID(elements []web.ElementView) string {
	id := displayID(elements)
	if !st.direct {
		return id
	}
	// Only an explicit edit can replace an unavailable default without
	// seeing a fresh render. Keep the field names, never their values.
	parts := []string{id}
	for i := range elements {
		e := &elements[i]
		if !decisionUnavailable(e) {
			continue
		}
		if !e.Automatic || e.Disabled || e.LabelsUnavailable {
			return "unavailable"
		}
		parts = append(parts, e.Field)
	}
	return strings.Join(parts, " ")
}

func (st klyftStep) displayChanged(index int, elements []web.ElementView, values formValues) bool {
	if previous := values.One(shownField(index)); previous != "" {
		id, pending, _ := strings.Cut(previous, " ")
		for _, field := range strings.Fields(pending) {
			if values.Has(autoPrefix + field) {
				return true
			}
		}
		return id != displayID(elements)
	}
	// A reload can remove the condition that hid this step. Only a
	// displayed step can vouch for the controls it collects.
	return !st.visible.IsZero() || st.form != nil && slices.ContainsFunc(st.form.Element, func(e config.Element) bool {
		return e.NamesAValue()
	})
}

// Match the prompt the user saw. Quote each field separately because moving
// "](" between a label and its destination can leave the raw text identical.
// This checks freshness, not authorization.
func (st klyftState) confirmationID() string {
	if st.confirm == "" {
		return ""
	}
	prompt := fmt.Appendf(nil, "%q", st.confirm)
	for _, span := range st.confirmProse {
		prompt = fmt.Appendf(prompt, " %q %q %q %t", span.Kind, span.Text, span.Href, span.NewTab)
	}
	sum := sha256.Sum256(prompt)
	return hex.EncodeToString(sum[:])
}

// handleKlyft renders a klyft's current step.
//
// State lives in the browser, posted back each time, so klyft keeps its promise
// of having no database and no session. The tradeoff is that closing the tab
// loses a half-finished klyft, which is the honest cost of that promise.
func (s *Server) handleKlyft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	k, ok := s.conf().Klyft[id]
	if !ok {
		s.renderMessage(w, r, http.StatusNotFound, "No such klyft",
			"There is no klyft called "+id+".",
			"Check the sidebar entry in klyft.toml, or the file name under klyfts/.")
		return
	}
	if !s.hasCredentials(r) {
		http.Redirect(w, r, "/unlock", http.StatusSeeOther)
		return
	}

	if k.HasOneTime() && r.Method == http.MethodGet {
		ensureResultOwner(w, r)
	}
	values, from, to, err := formState(w, r)
	if err != nil {
		s.answersTooLarge(w)
		return
	}

	// Only the launch URL supplies inputs. Redraws carry them in hidden
	// fields, and their query may contain routing data such as _draw.
	if r.Method != http.MethodPost {
		query := r.URL.Query()
		for _, name := range k.InputOrder {
			if query.Has(name) {
				values.Set(inputPrefix+name, query.Get(name))
			}
		}
	}
	if _, missing := s.klyftInputs(k, values); missing != "" {
		http.Error(w, "missing required input "+missing, http.StatusBadRequest)
		return
	}
	steps := s.klyftSteps(k)
	to = min(max(0, to), len(steps)-1)
	target := walkTarget{limit: to, validateThrough: -1, back: to < from}
	if to > from {
		target.validateThrough = to - 1
	}
	state := s.walkKlyft(r.Context(), k, values, target, s.credentials(r))
	s.renderKlyft(w, r, k, values, state.landingStep(k), state)
}

// formState reads what the browser has collected so far.
//
// from is where the browser is, to is where Next or Back is asking to go. The
// direction of travel is what lets a step be checked before it is left.
//
// A body klyft will not read is reported rather than treated as an empty form.
// A klyft's whole in-progress state travels in this post, so silently reading
// none of it puts the reader back on step one with every answer gone, and on
// the submit path it fires the write with nothing in it.
func formState(
	w http.ResponseWriter, r *http.Request,
) (values formValues, from, to int, err error) {
	values = make(formValues)

	if err := readForm(w, r); err != nil {
		return values, 0, 0, err
	}
	// The posted body only. r.Form merges the query into it, and a klyft opened
	// from a row button carries declared inputs there under bare names, which match
	// no control and would ride along as hidden inputs on every page of the flow.
	for name, posted := range r.PostForm {
		if name == stepField || name == confirmationField || name == reviewField || len(posted) == 0 {
			continue
		}
		// Every value, not one. Which of them matters is the control's
		// business, not this loop's: see formValues.
		values.Set(name, posted...)
	}
	// The hidden input is posted before the button, so the first _step is where
	// the browser is and the last is where it wants to go. On the very first GET
	// there is neither, and both stay at zero.
	//
	// The posted body only. A step is where a klyft's blocks have already run,
	// so honouring one from the query would let a link anyone can put in a page
	// reach work that the flow says is several answers away.
	if posted := r.PostForm[stepField]; len(posted) > 0 {
		from = atoiOr(posted[0], 0)
		if posted[0] == "-1" { // No step was visible when Run was drawn.
			from = -1
		}
		to = atoiOr(posted[len(posted)-1], from)
	}
	return values, from, to, nil
}

// answersTooLarge says the post was refused, in the one wording both klyft
// screens use.
func (s *Server) answersTooLarge(w http.ResponseWriter) {
	http.Error(w, "these answers are too large to read", http.StatusRequestEntityTooLarge)
}

// complaint names one control that is not ready, and why.
//
// Carries the field name alongside the message, so the message lands on the
// control rather than in a banner above it.
type complaint struct {
	Step  int
	Field string
	Why   string
}

// noComplaint is the nothing-is-wrong value. Step -1 rather than 0, because 0 is
// a real step.
var noComplaint = complaint{Step: -1}

// elementComplaint says what is wrong with one control, or nothing.
//
// The config author's own message is preferred over anything klyft could invent:
// they know why the rule exists, and "1 to 8 cores" beats "invalid value".
func elementComplaint(e *web.ElementView) string {
	switch {
	case e.ChoicesUnavailable:
		return e.Message
	case e.Disabled:
		return ""
	case e.Invalid && e.Message != "":
		return e.Message
	case e.Invalid:
		return "Not valid."
	case e.Required && e.Value == "":
		if e.RequiredMessage != "" {
			return e.RequiredMessage
		}
		return elementLabel(e) + " is required."
	}
	return ""
}

// renderKlyft draws one step of a klyft.
func (s *Server) renderKlyft(w http.ResponseWriter, r *http.Request, k *config.Klyft, values formValues, step int, walked klyftState) {
	steps := s.klyftSteps(k)
	view := &web.KlyftView{
		ID:    routeID(k.ID),
		Title: klyftTitle(k),
	}

	// onScreen names the values this step renders a control for. Those must not
	// also be carried as hidden inputs: a form with two controls of the same
	// name posts both, the stale hidden one is read first, and the visible
	// control can then never change anything.
	onScreen := make(map[string]bool)

	if step >= 0 && steps[step].review {
		view.IsReview = true
		view.Review = s.reviewItems(k, walked)
	}
	view.Submits = step < 0 || isLastStep(steps, walked, step)

	view.PostTo = "/klyfts/" + view.ID
	// A namespaced unit may itself be called submit. Its redraw must
	// never trigger the submit handler of a parent with the same path.
	if strings.HasSuffix(k.ID, "/submit") {
		view.PostTo += "?_draw=1"
	}
	view.Button = web.ActionView{Label: k.Button.Label, Icon: k.Button.Icon, ButtonClass: web.ButtonClassFor(k.Button.Style), Confirm: walked.confirm, ConfirmProse: walked.confirmProse}
	view.Current = step
	_, view.HasPrevious = walked.before(step)
	for i, st := range steps {
		// Drop what the walk found disabled. Anything it never reached stays,
		// since it may still be shown.
		if slices.Contains(walked.skipped, i) {
			delete(values, shownField(i))
			continue
		}
		view.Steps = append(view.Steps, web.StepMarker{
			Title: st.title,
			Done:  i < step,
			Here:  i == step,
		})
	}

	prepareFields(view, walked, onScreen)
	if step >= 0 && !view.IsReview {
		values.Set(shownField(step), steps[step].shownID(view.Elements))
	}
	view.Values = hiddenValues(values, onScreen)
	if view.IsReview && !walked.decisionUnavailable {
		view.Values = append(view.Values, web.HiddenValue{Field: reviewField, Value: "1"})
	}
	if view.Submits && walked.confirm != "" {
		view.Values = append(view.Values, web.HiddenValue{Field: confirmationField, Value: walked.confirmationID()})
	}

	page := s.page(r, view.Title, "/klyfts/"+view.ID)
	page.Notice = walked.notice(view)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering klyft", "klyft", k.ID, "error", err)
	}
}

func (st klyftState) notice(view *web.KlyftView) *web.Notice {
	switch {
	case st.collectionFailed && st.submitChanged:
		return &web.Notice{FocusOnNavigation: true, Text: "Nothing was submitted. Could not load the form. Try again."}
	case st.submitChanged:
		return &web.Notice{FocusOnNavigation: true, Text: "Nothing was submitted. Review the updated form and try again."}
	case view.Submits && st.decisionUnavailable:
		// An editable choice already tells the operator how to proceed.
		// Its message is visible even before the first validation pass.
		for i := range view.Elements {
			e := &view.Elements[i]
			if e.Automatic && e.AnswerUnavailable && e.Invalid && len(e.Options) > 0 {
				return nil
			}
		}
		return &web.Notice{FocusOnNavigation: true, Text: "Could not load the information for this action. Try again."}
	case st.firstLoadFailure >= 0 && st.firstLoadFailure < view.Current:
		return &web.Notice{Text: "Could not load choices for an earlier step. Your selections are saved. Try again."}
	default:
		return nil
	}
}

// hiddenValues carries values collected on earlier steps, skipping any the
// current step renders a control for.
//
// Sorted so the markup is stable between renders and a diff of two pages means
// something.
func hiddenValues(values formValues, onScreen map[string]bool) []web.HiddenValue {
	var out []web.HiddenValue
	for _, name := range values.Names() {
		if onScreen[name] {
			continue
		}
		// One input per value, not per name. A multiselect carrying three
		// choices needs three hidden inputs, or two of them are dropped the
		// moment the flow moves to the next step.
		for _, v := range values.All(name) {
			out = append(out, web.HiddenValue{Field: name, Value: v})
		}
	}
	return out
}

func prepareFields(view *web.KlyftView, walked klyftState, onScreen map[string]bool) {
	if view.IsReview {
		return
	}
	bad := walked.bad
	view.Elements = walked.elements
	for i := range view.Elements {
		e := &view.Elements[i]
		e.SetPostTo(view.PostTo)
		if e.Field != "" {
			onScreen[e.Field] = true
			onScreen[autoPrefix+e.Field] = true
		}
		// An empty required field says nothing on its own, which is right
		// when someone has only just arrived at the step. Once they have
		// tried to leave it, silence is the wrong answer.
		if bad.Field != "" && e.Field == bad.Field {
			e.Invalid = true
			if e.Message == "" && e.RequiredMessage == bad.Why {
				e.MessageProse = e.RequiredProse
			}
			e.Message = bad.Why
		}
	}
}
