// klyft's client behaviour.
//
// Deliberately small. The server owns every expression, every validation and
// every decision about what to render, including the run panel: the browser
// posts what it has stored and swaps in the rows that come back.
//
// What is left is what only a browser tab can answer: which theme you prefer,
// where you had scrolled to, and which runs this browser remembers.
//
// No framework. htmx posts and swaps; everything below is plain DOM.
(function () {
  "use strict";

  var RUNS_KEY = "klyft-runs";

  // How many runs this browser keeps. The retention policy lives here, not on
  // the server, which only bounds what it will parse out of one post.
  var RUNS_MAX = 100;

  // And how large the post may get. A [meta] value has no length cap, so a
  // config recording a response body fills this far faster than RUNS_MAX does.
  //
  // Without it the panel can reach a state with no way out: the whole list is
  // posted on every redraw, the server refuses a body over its own limit, the
  // panel swallows its own errors so nothing is shown, and the trash button is
  // only drawn once rows come back. It would sit there saying nothing has run
  // from this browser, holding runs it could neither show nor clear.
  //
  // Measured as encoded bytes, because that is what the server bounds. The
  // length of the JSON is not the same number: it counts UTF-16 units, and one
  // Japanese character is one unit, three bytes, and nine once percent-encoded.
  // Well under the server's cap, since the same form also posts an `open` field
  // per expanded row.
  var RUNS_POST_MAX = 768 * 1024;

  // --- Theme ---------------------------------------------------------------

  function currentTheme() {
    return document.documentElement.classList.contains("dark") ? "dark" : "light";
  }

  // Scripted rather than posted as a form, because klyft's in-progress state
  // lives in the browser: a klyft half filled in is a page of form fields, and
  // navigating to change a colour would throw the answers away.
  //
  // The cookie is the only store. It is what the server renders the next page
  // from, so a second copy in localStorage could only ever disagree with it.
  function applyTheme(theme) {
    document.documentElement.classList.toggle("dark", theme === "dark");
    fetch("/theme", {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: "theme=" + encodeURIComponent(theme),
    }).catch(function () {
      // A failed write only costs a flash on the next load, not correctness.
    });
  }

  function initTheme() {
    document.querySelectorAll("[data-theme-toggle]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        applyTheme(currentTheme() === "dark" ? "light" : "dark");
      });
    });
  }

  // --- Run history ---------------------------------------------------------
  //
  // klyft has no database, so a finished run leaves the server after its TTL
  // and this is the only thing that still remembers it. No inputs; the message
  // is whatever the request's `error` chose, and without one that is the
  // response body, already redacted and shortened by the server.
  //
  // The panel itself is drawn by the server. All that happens here is handing
  // the stored list over on the way out and keeping what comes back.

  // Trimmed on the way out as well as in, so a browser already holding more
  // than the server will read heals itself on the next draw instead of posting
  // a body that is refused every time.
  function loadRuns() {
    try {
      return trimRuns(localStorage.getItem(RUNS_KEY) || "[]");
    } catch (e) {
      // Private mode. The panel asks about the ids it posts and posts none, so
      // it stays empty rather than showing anything it should not.
      return "[]";
    }
  }

  // saveRuns stores the list, dropping the oldest until it fits.
  //
  // Every write goes through here, the merged list the server echoes back
  // included, so what this browser keeps stays something the server will read.
  function saveRuns(json) {
    try {
      localStorage.setItem(RUNS_KEY, trimRuns(json));
    } catch (e) {
      // Storage full or blocked. The panel still works for this page load.
    }
  }

  // postedBytes is the size of the body this list becomes. Percent-encoding
  // emits only ASCII, so the encoded length is the byte count.
  function postedBytes(json) {
    return new URLSearchParams({ history: json }).toString().length;
  }

  function trimRuns(json) {
    if (postedBytes(json) <= RUNS_POST_MAX) return json;

    var runs;
    try {
      runs = JSON.parse(json);
    } catch (e) {
      return "[]";
    }
    if (!Array.isArray(runs)) return "[]";

    // Oldest first, the list being newest-first. Down to none if a single run
    // is over the cap on its own: one klyft cannot show is worth less than a
    // panel that works.
    while (runs.length > 0 && postedBytes(json) > RUNS_POST_MAX) {
      runs.pop();
      json = JSON.stringify(runs);
    }
    return json;
  }

  // recordRun puts one run at the top of the stored list, replacing any entry
  // already there under the same id.
  //
  // Only two things reach this: a run the server has just acknowledged, and a
  // request that never got that far. Everything else about a run arrives
  // already merged, from the server.
  function recordRun(run) {
    var runs;
    try {
      runs = JSON.parse(loadRuns());
    } catch (e) {
      runs = [];
    }
    if (!Array.isArray(runs)) runs = [];

    runs = runs.filter(function (r) {
      return r && r.id !== run.id;
    });
    runs.unshift(run);
    saveRuns(JSON.stringify(runs.slice(0, RUNS_MAX)));
  }

  function panelForm() {
    return document.querySelector("[data-runpanel-form]");
  }

  function setPanelOpen(open) {
    var panel = document.querySelector("[data-runpanel]");
    if (panel) panel.open = open;
  }

  // refreshPanel asks the server to redraw it now rather than on the next tick.
  function refreshPanel() {
    var form = panelForm();
    if (form && window.htmx) window.htmx.trigger(form, "klyft:refresh");
  }

  // Whether something is open that a redraw would take away mid-sentence.
  //
  // Declared by the markup rather than found by where it sits. The two that
  // count are in different parts of the panel, and the drawer and a widget's
  // confirmation are popovers in it too, so position answers this wrong.
  function panelPopoverOpen() {
    return !!document.querySelector("[data-runs-hold]:popover-open");
  }

  function initRunPanel() {
    var panel = document.querySelector("[data-runpanel]");
    if (panel) {
      // Told to the server so the next page renders at this height already. A
      // panel that opens itself after first paint moves what is above it.
      panel.addEventListener("toggle", function () {
        document.cookie =
          "klyft-runs-open=" + (panel.open ? "1" : "0") +
          "; path=/; max-age=31536000; samesite=strict" +
          (location.protocol === "https:" ? "; secure" : "");
      });
    }

    // Clearing what this browser remembers. Forget drops it too, but only along
    // with the credentials, and wanting one is not wanting the other.
    //
    // Delegated because the button arrives with an out-of-band swap. It only
    // stores: the popover closing already asks for the redraw, and doing it
    // here as well would race that, since this runs before the popover hides.
    document.body.addEventListener("click", function (e) {
      if (!e.target.closest("[data-clear-runs]")) return;
      saveRuns("[]");
    });

    // What this browser remembers, on every request the panel makes. Read here
    // rather than written into the field ahead of time, so a run recorded a
    // moment ago is always included.
    document.body.addEventListener("htmx:configRequest", function (e) {
      var elt = e.detail && e.detail.elt;
      if (elt && elt.matches("[data-runpanel-form]")) {
        e.detail.parameters.history = loadRuns();
      }
    });

    // The server echoes the merged list back into the same field it read.
    document.body.addEventListener("htmx:afterSwap", function () {
      var field = document.querySelector("[data-runpanel-history]");
      if (field) saveRuns(field.value);
    });

    // A swap would take whatever is open away mid-sentence, and HTML has no way
    // to say "not while I am reading this".
    document.body.addEventListener("htmx:beforeRequest", function (e) {
      var elt = e.detail && e.detail.elt;
      if (elt && elt.matches("[data-runpanel-form]") && panelPopoverOpen()) {
        e.preventDefault();
      }
    });

    // Cancelling does not defer the request, it ends the chain: the panel re-arms
    // only through the trigger on a freshly swapped form, and htmx fires a `load`
    // trigger once per element. No swap, no new form, no next tick. So closing
    // the popover has to start it again by hand.
    document.body.addEventListener("toggle", function (e) {
      var el = e.target;
      if (e.newState === "closed" && el.matches && el.matches("[popover]")) {
        refreshPanel();
      }
    }, true);
  }

  // --- Request errors --------------------------------------------------------
  //
  // htmx swaps nothing on a 4xx or 5xx, and an action button asks for no swap
  // at all, so without this a refused action leaves the page identical to a
  // successful one.
  function initRequestErrors() {
    document.body.addEventListener("htmx:responseError", function (e) {
      var xhr = e.detail && e.detail.xhr;
      var text = xhr && xhr.responseText ? xhr.responseText.trim() : "";
      reportFailure(e, text || (xhr ? "refused with " + xhr.status : "refused"));
    });

    document.body.addEventListener("htmx:sendError", function (e) {
      reportFailure(e, "could not reach klyft");
    });
  }

  // Whether a failed request was the panel asking to redraw itself.
  //
  // Its own refresh is not a run. It retries every second while anything is
  // going, so recording each attempt would fill the history with rows about the
  // history, and an unreachable server would write one per second.
  function isPanelRequest(e) {
    var elt = e.detail && e.detail.requestConfig && e.detail.requestConfig.elt;
    return !!(elt && elt.closest && elt.closest("[data-runpanel-form]"));
  }

  // Recorded as a run, because that is where a reader already looks for what
  // happened. It never reached the server, so this browser is the only place it
  // can be recorded at all.
  function reportFailure(e, message) {
    if (isPanelRequest(e)) return;

    var cfg = e.detail && e.detail.requestConfig;
    recordRun({
      id: "local-" + Date.now() + "-" + Math.random().toString(36).slice(2, 8),
      request: (cfg && cfg.path) || "request",
      // run.OutcomeError. The server never sees this run, so it never corrects
      // the word, and a spelling it does not know draws in the neutral badge:
      // a request that failed would look like one that did nothing.
      outcome: "error",
      done: true,
      message: message.slice(0, 300),
      started: new Date().toISOString(),
      elapsed: "",
    });
    setPanelOpen(true);
    refreshPanel();
  }

  // --- Scroll ----------------------------------------------------------------
  //
  // The scroll container is #scroller, which htmx never swaps, so editing a
  // field leaves the position alone by construction rather than by restoring it
  // afterwards. This is the opposite problem: the swaps that really are a new
  // surface, where arriving already scrolled halfway down is wrong.
  function initScroll() {
    var keep = 0;

    // Captured before the swap, because taking the element out of the scroll
    // container collapses its scrollHeight to zero, which clamps scrollTop to
    // zero. Putting the content back does not restore the position: by then the
    // number is already gone. Moving the scroll onto a wrapper htmx never swaps
    // is necessary but not sufficient on its own.
    document.body.addEventListener("htmx:beforeSwap", function () {
      var scroller = document.getElementById("scroller");
      keep = scroller ? scroller.scrollTop : 0;
    });

    document.body.addEventListener("htmx:afterSwap", function (e) {
      var scroller = document.getElementById("scroller");
      if (!scroller) return;

      // Some swaps really are a new place, and arriving already scrolled
      // halfway down is wrong. Which ones is declared by the markup rather than
      // guessed at here.
      var trigger = e.detail && e.detail.requestConfig && e.detail.requestConfig.elt;
      if (trigger && trigger.closest("[data-scroll-top]")) {
        scroller.scrollTop = 0;
        // A message is on a control up the form, and scrolling to the top
        // without moving focus leaves a keyboard user to hunt for it.
        var invalid = document.querySelector('[aria-invalid="true"]');
        if (invalid) invalid.focus();
        return;
      }
      scroller.scrollTop = keep;
    });
  }

  // --- Wiring --------------------------------------------------------------

  // Forget clears the credentials the server holds. The run history is the half
  // only the browser has, and it names every request that was fired and whatever
  // [meta] recorded about it, so leaving it behind would mean a locked instance
  // still showing what the last person did.
  function initForget() {
    var form = document.querySelector("[data-forget]");
    if (!form) return;
    form.addEventListener("submit", function () {
      try {
        localStorage.removeItem(RUNS_KEY);
      } catch (e) {
        // Storage blocked. The server still drops its own half.
      }
    });
  }

  function init() {
    initScroll();
    initTheme();
    initRunPanel();
    initForget();
    initRequestErrors();

    // The server answers an action with the run id before the work finishes, so
    // the browser can record it and still find the run after a reload. Stored
    // with only what is known now; the rest arrives merged on the next draw.
    document.body.addEventListener("klyft:run-started", function (e) {
      if (!e.detail || !e.detail.id) return;
      recordRun({
        id: e.detail.id,
        request: e.detail.request,
        kind: e.detail.kind,
        outcome: "running",
        done: false,
        started: new Date().toISOString(),
      });
      setPanelOpen(true);
      refreshPanel();
    });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
