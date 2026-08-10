package server

import (
	"net/http"
	"slices"

	"github.com/ImGajeed76/klyft/internal/config"
	"github.com/ImGajeed76/klyft/internal/web"
)

// stepField is the hidden input naming which step the browser is on.
const stepField = "_step"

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

	values, from, to, err := s.formState(w, r)
	if err != nil {
		s.answersTooLarge(w)
		return
	}

	// Going forward is the only direction that has to be earned. Back must
	// always work, or a mistake three steps ago becomes a dead end.
	if to > from {
		if bad := s.firstIncompleteStep(r, k, values, from); bad.Step >= 0 {
			s.renderKlyft(w, r, k, values, bad.Step, false, bad)
			return
		}
	}
	s.renderKlyft(w, r, k, values, to, to < from, noComplaint)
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
func (s *Server) formState(
	w http.ResponseWriter, r *http.Request,
) (values formValues, from, to int, err error) {
	values = make(formValues)

	if err := readForm(w, r); err != nil {
		return values, 0, 0, err
	}
	// The posted body only. r.Form merges the query into it, and a klyft opened
	// from a row button carries its prefill there under bare names, which match
	// no control and would ride along as hidden inputs on every page of the flow.
	for name, posted := range r.PostForm {
		if name == stepField || len(posted) == 0 {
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
		to = atoiOr(posted[len(posted)-1], from)
	}
	// A row button opening a klyft passes context in the query string. Stored
	// under step 0's prefix, because a link always opens the first step.
	query := r.URL.Query()
	for name := range query {
		field := fieldName(fieldPrefix(0), name)
		if !values.Has(field) {
			values.Set(field, query.Get(name))
		}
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

// firstIncompleteStep finds the earliest form step at or before limit that is
// not ready to be left.
//
// htmx posts rather than submitting natively, and anything can post here, so
// the browser's attributes are not a check.
func (s *Server) firstIncompleteStep(
	r *http.Request, k *config.Klyft, values formValues, limit int,
) complaint {
	return s.checkKlyft(r.Context(), k, values, limit, s.credentials(r))
}

// elementComplaint says what is wrong with one control, or nothing.
//
// The config author's own message is preferred over anything klyft could invent:
// they know why the rule exists, and "1 to 8 cores" beats "invalid value".
func elementComplaint(e *web.ElementView) string {
	switch {
	case e.Invalid && e.Message != "":
		return e.Message
	case e.Invalid:
		return "Not valid."
	case e.Required && e.Value == "":
		return elementLabel(e) + " is required."
	}
	return ""
}

// renderKlyft draws one step of a klyft.
//
// back decides which way a disabled step sends the reader; see landOn.
func (s *Server) renderKlyft(
	w http.ResponseWriter, r *http.Request,
	k *config.Klyft, values formValues, step int, back bool, bad complaint,
) {
	steps := s.klyftSteps(k)
	if step >= len(steps) {
		step = len(steps) - 1
	}
	if step < 0 {
		step = 0
	}

	creds := s.credentials(r)

	view := &web.KlyftView{
		ID:    k.ID,
		Title: klyftTitle(k),
	}

	// onScreen names the values this step renders a control for. Those must not
	// also be carried as hidden inputs: a form with two controls of the same
	// name posts both, the stale hidden one is read first, and the visible
	// control can then never change anything.
	onScreen := make(map[string]bool)

	// The review needs no walk to reach it: reviewItems does its own.
	var walked klyftState
	if !steps[step].review {
		walked = s.walkKlyft(r.Context(), k, values, step, creds)
		step = s.landOn(r.Context(), k, values, creds, step, back, &walked)
	}
	if steps[step].review {
		view.IsReview = true
		view.Review, walked = s.reviewItems(r.Context(), k, values, creds)
	}
	view.Submits = isLastStep(steps, walked, step)

	view.Current = step
	for i, st := range steps {
		// Drop what the walk found disabled. Anything it never reached stays,
		// since it may still be shown.
		if slices.Contains(walked.skipped, i) {
			continue
		}
		view.Steps = append(view.Steps, web.StepMarker{
			Title: st.title,
			Done:  i < step,
			Here:  i == step,
		})
	}

	if !view.IsReview {
		view.Elements = walked.elements
		for i := range view.Elements {
			e := &view.Elements[i]
			e.SetPostTo("/klyfts/" + k.ID)
			if e.Field != "" {
				onScreen[e.Field] = true
			}
			// An empty required field says nothing on its own, which is right
			// when someone has only just arrived at the step. Once they have
			// tried to leave it, silence is the wrong answer.
			if bad.Field != "" && e.Field == bad.Field {
				e.Invalid = true
				e.Message = bad.Why
			}
		}
	}
	view.Values = hiddenValues(values, onScreen)

	page := s.page(r, view.Title, "/klyfts/"+k.ID)
	page.Klyft = view

	if err := s.tmpl.Render(w, http.StatusOK, "klyft", page); err != nil {
		s.log.Error("rendering klyft", "klyft", k.ID, "error", err)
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
