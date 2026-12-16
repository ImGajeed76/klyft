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
    // The page surface changes instantly. Finish color transitions in
    // this same frame to keep text readable, without interrupting motion.
    for (const animation of document.getAnimations()) {
      if (animation instanceof CSSTransition &&
          (animation.transitionProperty.endsWith("color") || animation.transitionProperty === "box-shadow")) {
        animation.finish();
      }
    }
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

  // A native modal makes everything behind the question inert. Support
  // browsers with showModal but without declarative button commands.
  function initOverlays() {
    if (!("commandForElement" in HTMLButtonElement.prototype)) {
      document.addEventListener("click", (event) => {
        const button = event.target.closest("button[commandfor]");
        if (!button) return;
        const dialog = document.getElementById(button.getAttribute("commandfor"));
        if (button.getAttribute("command") === "show-modal") dialog.showModal();
        else dialog.close();
      });
    }

    // Switching to a persistent sidebar must also remove the mobile backdrop.
    const sidebar = document.getElementById("sidebar");
    if (!sidebar) return;
    window.matchMedia("(min-width: 48rem)").addEventListener("change", (event) => {
      if (event.matches && sidebar.matches(":popover-open")) sidebar.hidePopover();
    });
  }

  function panelDialogOpen() {
    return !!document.querySelector("[data-runs-hold]:modal");
  }

  function initRunPanel() {
    var panel = document.querySelector("[data-runpanel]");
    let refreshAfterClose = false;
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
    // stores: the dialog closing already asks for the redraw, and doing it
    // here as well would race that, since this runs before the dialog hides.
    document.body.addEventListener("click", function (e) {
      if (!e.target.closest("[data-clear-runs]")) return;
      saveRuns("[]");
      refreshAfterClose = true;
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

    // A panel response can predate a new run or Clear. Re-read the current
    // list before letting that response replace the panel or its storage.
    document.body.addEventListener("htmx:beforeSwap", function (event) {
      if (!isPanelRequest(event)) return;
      if (panelDialogOpen()) {
        refreshAfterClose = true;
        event.preventDefault();
      } else if (event.detail.requestConfig.parameters.history !== loadRuns()) {
        event.preventDefault();
        queueMicrotask(refreshPanel);
      }
    });

    document.body.addEventListener("htmx:afterSwap", function (event) {
      if (!event.target.matches("[data-runpanel-form]")) return;
      const field = event.target.querySelector("[data-runpanel-history]");
      if (field) saveRuns(field.value);
    });

    // A swap would take whatever is open away mid-sentence, and HTML has no way
    // to say "not while I am reading this".
    document.body.addEventListener("htmx:beforeRequest", function (e) {
      var elt = e.detail && e.detail.elt;
      if (elt && elt.matches("[data-runpanel-form]") && panelDialogOpen()) {
        refreshAfterClose = true;
        e.preventDefault();
      }
    });

    // Cancelling does not defer the request, it ends the chain: the panel re-arms
    // only through the trigger on a freshly swapped form, and htmx fires a `load`
    // trigger once per element. No swap, no new form, no next tick. So closing
    // the dialog must resume a missed poll. Otherwise leave the trigger
    // in place so the browser can return keyboard focus to it.
    document.body.addEventListener("close", function (e) {
      if (!refreshAfterClose || !e.target.matches("[data-runs-hold]")) return;
      refreshAfterClose = false;
      if (loadRuns() === "[]") panel.closest("section").focus({ preventScroll: true });
      refreshPanel();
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

  // Filtering can move the same action to a different row number. The
  // accessible label names the action and its row. Never guess between
  // duplicates or move focus to a different action at the old position.
  function uniqueRowAction(table, label) {
    const matches = [...table.querySelectorAll("tbody [aria-label]:is(button, a):not(dialog *)")]
      .filter((control) => control.getAttribute("aria-label") === label);
    return matches.length === 1 ? matches[0] : null;
  }

  function rowFocusTarget() {
    const active = document.activeElement;
    const table = active?.closest("[data-table-scroll]");
    if (!table || !active.matches("tbody [aria-label]:is(button, a)")) return null;
    const label = active.getAttribute("aria-label");
    return {
      id: table.dataset.tableScroll,
      label: uniqueRowAction(table, label) === active ? label : null,
    };
  }

  // The table and its viewport can resize independently. Keep native scroll
  // and expose a keyboard stop only when there is somewhere to scroll.
  function updateTableEdge(scroller) {
    const remaining = scroller.scrollWidth - scroller.clientWidth - scroller.scrollLeft;
    scroller.toggleAttribute("data-more-columns", remaining > 1);
    scroller.toggleAttribute("data-scrolled", scroller.scrollLeft > 1);
  }

  function updateTableScroll(scroller) {
    const atEnd = scroller.hasAttribute("data-scrolled") && !scroller.hasAttribute("data-more-columns");
    const overflow = scroller.scrollWidth > scroller.clientWidth;
    // Revealing the action captions can change column widths and the scroll limit.
    scroller.toggleAttribute("data-overflow", overflow);
    // A group of actions must fit together beside the pinned label, even
    // at the right scroll limit. Header widths match their entire columns.
    const [leading, ...columns] = scroller.querySelectorAll("thead th");
    const first = leading?.offsetWidth ?? 0;
    // Give a trailing action group the space beside the pinned label on
    // narrow screens. Only expand it if the other columns already overflow,
    // so widening the viewport can always remove horizontal scrolling.
    const last = columns.at(-1)?.offsetWidth ?? 0;
    const room = scroller.scrollWidth - last > scroller.clientWidth
      ? scroller.clientWidth - first : 0;
    // htmx restores the scroller's style during settle. Keep measurements
    // on the frame so a swap cannot briefly shrink the last column.
    const frame = scroller.parentElement;
    frame.style.setProperty("--action-space", room + "px");
    const pin = overflow && first > 0 && first <= scroller.clientWidth * 0.4 &&
      columns.every(column => first + column.offsetWidth <= scroller.clientWidth);
    frame.style.setProperty("--pinned-width", (pin ? first : 0) + "px");
    scroller.toggleAttribute("data-pinned", pin);
    if (atEnd) scroller.scrollLeft = scroller.scrollWidth;
    updateTableEdge(scroller);
    scroller.tabIndex = overflow || scroller.scrollHeight > scroller.clientHeight ? 0 : -1;
  }

  function initScroll() {
    // Tab reveals only the focused button. Keep its target and sibling
    // actions visible too when the whole cell fits beside the pinned column.
    document.addEventListener("focusin", (event) => {
      const control = event.target;
      if (!control.matches(".k-row-actions :focus-visible:not(dialog *)")) return;
      const scroller = control.closest("[data-table-scroll][data-overflow]");
      if (!scroller) return;
      const cell = control.closest("td").getBoundingClientRect();
      const edge = scroller.getBoundingClientRect().left;
      const start = edge + (parseFloat(getComputedStyle(scroller).scrollPaddingInlineStart) || 0);
      const end = edge + scroller.clientWidth;
      if (Math.round(cell.width) > end - start) return;
      if (cell.right > end) scroller.scrollLeft += Math.ceil(cell.right - end);
      else if (cell.left < start) scroller.scrollLeft -= Math.ceil(start - cell.left);
    });
    document.addEventListener("scroll", (event) => {
      if (event.target.matches?.("[data-table-scroll]")) updateTableEdge(event.target);
    }, true);
    const observer = new ResizeObserver((entries) => {
      const changed = new Set(entries.map(({target}) => target.closest("[data-table-scroll]")));
      for (const scroller of changed) updateTableScroll(scroller);
    });
    function watchTables(root) {
      observer.disconnect();
      for (const scroller of root.querySelectorAll("[data-table-scroll]")) {
        observer.observe(scroller);
        observer.observe(scroller.querySelector("table"));
      }
    }
    watchTables(document);
    const tables = new Map();
    let top = 0;
    let pagerFocus, rowFocus;
    document.body.addEventListener("htmx:beforeSwap", (event) => {
      const { target } = event.detail;
      if (target.id !== "content") return;
      top = document.getElementById("scroller").scrollTop;
      const trigger = event.detail.requestConfig.elt;
      // The pager may still have focus when a timer refreshes the view.
      // Only an explicit page turn should scroll it back into sight.
      pagerFocus = trigger === document.activeElement && trigger.matches("[data-pager] button")
        ? trigger.id : null;
      rowFocus = rowFocusTarget();
      tables.clear();
      for (const table of target.querySelectorAll("[data-table-scroll]")) {
        const left = table.scrollLeft;
        if (left > 0) {
          tables.set(table.dataset.tableScroll, {
            left,
            atEnd: table.scrollWidth - table.clientWidth - left <= 1,
          });
        }
      }
    });

    document.body.addEventListener("htmx:afterSwap", (event) => {
      if (event.target.id !== "content") return;
      watchTables(event.target);
      const trigger = event.detail.requestConfig.elt;
      const navigation = trigger.matches("[data-scroll-top]");
      document.getElementById("scroller").scrollTop = navigation ? 0 : top;
      if (navigation) {
        // A slow navigation can finish after the user has moved to Runs
        // or another control outside the part of the page we replaced.
        const active = document.activeElement;
        if (active && active !== document.body && active !== document.documentElement &&
            !event.target.contains(active)) return;
        // Disabled selects and empty radio groups cannot receive focus.
        // Prefer an editable field, then the error that explains the refusal.
        const control = event.target.querySelector(
          '[aria-invalid="true"]:enabled, [role="radiogroup"][aria-invalid="true"] input:enabled',
        );
        const error = event.target.querySelector('[data-field-error], [role="alert"][tabindex="-1"]');
        // After Next or Back the old button is gone. Start at the new
        // step so Tab reaches its controls before leaving the form.
        const destination = event.target.querySelector('[aria-current="step"], #run-heading');
        (control || error || destination)?.focus();
        return;
      }
      // htmx restores focus by ID unless the same button became disabled
      // on the first or last page. Keep keyboard users inside that pager.
      if (pagerFocus) {
        const button = document.getElementById(pagerFocus);
        const next = button?.disabled
          ? button.closest("[data-pager]").querySelector("button:enabled")
          : button;
        // A longer page can move the pager below the old scroll position.
        next?.focus({ preventScroll: true });
        next?.scrollIntoView({ block: "nearest", inline: "nearest" });
      }
      if (rowFocus) {
        const card = document.getElementById("table-" + rowFocus.id);
        const control = card && rowFocus.label && uniqueRowAction(card, rowFocus.label);
        const destination = control && !control.disabled ? control : card;
        destination?.focus({ preventScroll: true });
      }
      for (const table of event.target.querySelectorAll("[data-table-scroll]")) {
        const saved = tables.get(table.dataset.tableScroll);
        if (!saved) continue;
        // Restore against the final width, before ResizeObserver's first pass.
        updateTableScroll(table);
        table.scrollLeft = saved.atEnd ? table.scrollWidth : saved.left;
        updateTableEdge(table);
      }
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
    initOverlays();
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

// Each redraw replaces all of #content. An older response must not erase
// edits made while the next request is still waiting for its debounce.
const redraws = new WeakMap();
const deferredReads = new WeakMap();
const pendingFilters = new WeakSet();
// A number edit has no replacement request until change. If the user
// reverts it before blur, an earlier form or view read still needs to finish.
const interruptedReads = new WeakMap();
// This mark lasts until the edited view is replaced, including while a
// request is in flight, deferred, or retried after a failed read.
const editedViews = new WeakSet();

// While a redraw is pending the visible filters can disagree with the
// destinations in the old markup. Only a fresh render can supply new ones.
// A number reverted before blur is the exception: it never fires change.
const staleActions = new WeakMap();
function suspendActions(content, field) {
  const reverted = field.type === "number" && field.value === field.defaultValue && !field.validity.badInput;
  for (const action of content.querySelectorAll("[data-action-filters]")) {
    if (!action.dataset.actionFilters.split(" ").includes(field.name)) continue;
    let state = staleActions.get(action);
    if (!state) {
      if (reverted || action.disabled) continue;
      state = { fields: new Set(), href: action.getAttribute("href") };
      staleActions.set(action, state);
    }
    if (reverted) state.fields.delete(field.name);
    else state.fields.add(field.name);
    const stale = state.fields.size > 0;
    if (state.href !== null) {
      // Removing href also prevents opening the previous target in a new tab.
      if (stale) action.removeAttribute("href");
      else action.setAttribute("href", state.href);
      action.inert = stale;
    } else {
      action.disabled = stale;
    }
  }
}

function markEditedControl(event) {
  const field = event.target;
  if (!field.name || !field.closest("#klyft-form")) return;
  const content = field.closest("#content");
  if (event.type === "input") {
    const current = redraws.get(content);
    const displaced = deferredReads.get(content) ?? current?.source;
    if (field.type === "number" && displaced && displaced !== content && isRedraw(displaced)) {
      interruptedReads.set(content, displaced);
    }
    deferredReads.delete(content);
    current?.xhr.abort();
    if (field.matches('[hx-post^="/views/"]')) pendingFilters.add(content);
  }
  if (field.name.startsWith("filter_")) {
    suspendActions(content, field);
    if (field.type !== "number" || event.type === "change") editedViews.add(content);
  }
  // An explicit edit, including a clear, ends automatic defaulting.
  const marker = document.getElementsByName("_auto_" + field.name)[0];
  if (marker instanceof HTMLInputElement) marker.remove();
}
document.addEventListener("input", markEditedControl, true);
document.addEventListener("change", markEditedControl, true);

document.addEventListener("focusout", (event) => {
  // Reverting a number before blur produces input but no change request.
  if (event.target.matches('#klyft-form input[type="number"]')) {
    const target = event.target.closest("#content");
    pendingFilters.delete(target);
    const source = interruptedReads.get(target);
    if (source) {
      interruptedReads.delete(target);
      deferredReads.set(target, source);
      resumeRead(target);
    }
  }
});

document.addEventListener("htmx:configRequest", (event) => {
  const { target, parameters } = event.detail;
  if (editedViews.has(target)) parameters._filter_changed = "1";
});

document.addEventListener("htmx:beforeRequest", (event) => {
  const { elt, target, xhr } = event.detail;
  if (target?.id !== "content") return;
  const current = redraws.get(target);
  // A table click already carries the filters. A delayed input event
  // must not cancel the sort or page choice. A fresh keystroke aborts
  // the click in markEditedControl before it schedules its own read.
  const pending = deferredReads.get(target) ?? current?.source;
  if (elt.name?.startsWith("filter_") && pending?.matches("button[hx-vals]")) {
    event.preventDefault();
    return;
  }
  // The manual Refresh button lives in the header, outside the area its
  // request redraws. A timer must not abort that read to start its own.
  if (elt === target && (document.hidden || pendingFilters.has(target) ||
      current || deferredReads.has(target) || readBlocked(target))) {
    event.preventDefault();
    return;
  }
  // Refresh would post the edited filter before its debounce expires,
  // losing the filter trigger that resets pagination. Let the edit or
  // an explicit sort/page request finish its own refresh.
  if (elt.matches("[data-refresh]") &&
      (pendingFilters.has(target) || deferredReads.has(target) || (current && current.source !== target))) {
    event.preventDefault();
    return;
  }
  // A delayed control post must never supersede Next, Back or Submit.
  if (target.querySelector("[data-scroll-top].htmx-request")) {
    event.preventDefault();
    return;
  }
  deferredReads.delete(target);
  interruptedReads.delete(target);
  pendingFilters.delete(target);
  current?.xhr.abort();
  // Wait before sending when possible. Discarding a response after the
  // fact would execute every upstream read twice for a single click.
  if (isRedraw(elt) && readBlocked(target)) {
    deferredReads.set(target, elt);
    event.preventDefault();
    return;
  }
  if (!elt.matches("[data-scroll-top]")) {
    redraws.set(target, { xhr, source: elt });
    xhr.addEventListener("loadend", () => {
      if (redraws.get(target)?.xhr === xhr) redraws.delete(target);
    }, { once: true });
  }
});

// Only repeat reads. A klyft submit and its form controls can share a
// path, so identify the fields explicitly. Never replay navigation or writes.
function isRedraw(source) {
  return source.matches('[hx-post^="/views/"], :is(input, select, textarea)[hx-post^="/klyfts/"]');
}

// A swap must leave an open confirmation or a pending action attached.
// Timer reads can wait for the next tick.
function readBlocked(target) {
  return document.querySelector("dialog:modal") ||
    target.querySelector('[data-action-menu]:popover-open, [hx-swap="none"].htmx-request');
}

document.addEventListener("htmx:beforeSwap", (event) => {
  const { requestConfig, target } = event.detail;
  if (target?.id !== "content") return;
  const source = requestConfig.elt;
  if (isRedraw(source) && readBlocked(target)) {
    event.preventDefault();
    if (source !== target) deferredReads.set(target, source);
  }
});

function resumeRead(target) {
  const source = deferredReads.get(target);
  if (!source || readBlocked(target)) return;
  deferredReads.delete(target);
  if (source.isConnected) {
    // htmx rejects without a reason on abort (a newer edit) or a network
    // failure (reported by the normal htmx error handlers).
    htmx.ajax("POST", source.getAttribute("hx-post"), {
      source, target, select: "#content", swap: "outerHTML",
    }).catch((error) => {
      if (error !== undefined) throw error;
    });
  }
}

document.addEventListener("close", () => {
  // A link dialog may be outside the replaced area.
  resumeRead(document.getElementById("content"));
}, true);

document.addEventListener("htmx:afterRequest", (event) => {
  const source = event.detail.requestConfig.elt;
  if (source.matches('[hx-swap="none"]')) resumeRead(source.closest("#content"));
});

// queue:none covers the pending request. A very fast acknowledgement
// may finish between the two clicks of the same pointer gesture.
document.addEventListener("click", (event) => {
  if (event.detail > 1 && event.target.closest('button[hx-post][hx-swap="none"]:not([commandfor])')) {
    event.preventDefault();
    event.stopImmediatePropagation();
  }
}, true);

// Indicate explicit navigation and actions, never background reads or
// keystrokes. Only navigation has a spinner slot. The submitter identifies
// Back vs Next even though the form sends both requests.
document.addEventListener("htmx:beforeSend", (event) => {
  const { elt, requestConfig, xhr } = event.detail;
  const button = requestConfig.triggeringEvent?.submitter ?? elt;
  const navigation = button.matches("button[data-scroll-top], button[data-refresh]");
  if (!navigation && !button.matches('button[hx-swap="none"]')) return;
  button.setAttribute("aria-busy", "true");
  const delay = navigation ? setTimeout(() => button.setAttribute("data-waiting", ""), 150) : null;
  xhr.addEventListener("loadend", () => {
    clearTimeout(delay);
    button.removeAttribute("data-waiting");
    button.removeAttribute("aria-busy");
  }, { once: true });
});

// Row actions use native light dismissal and a top-layer popover, outside
// the table's clip. Align to the trigger's end and flip above it when the
// remaining height would hide items. offsetWidth is unaffected by animation.
function placeActionMenu(menu) {
  const trigger = menu.previousElementSibling.getBoundingClientRect();
  const viewport = document.documentElement;
  const edge = 8, gap = 4;
  const below = viewport.clientHeight - trigger.bottom - gap - edge;
  const above = trigger.top - gap - edge;
  const flip = menu.scrollHeight > below && above > below;
  menu.dataset.side = flip ? "top" : "bottom";
  menu.style.maxHeight = Math.max(0, flip ? above : below) + "px";
  const right = Math.min(trigger.right, viewport.clientWidth - edge);
  menu.style.left = Math.max(edge, right - menu.offsetWidth) + "px";
  menu.style.top = (flip ? trigger.top - gap - menu.offsetHeight : trigger.bottom + gap) + "px";
}

function actionChoices(menu) {
  return [...menu.querySelectorAll('[role="menuitem"]:not(:disabled, [inert])')];
}

function dismissActionMenu(menu) {
  menu.hidePopover();
  menu.previousElementSibling.focus({ preventScroll: true });
}

document.addEventListener("beforetoggle", (event) => {
  const menu = event.target;
  if (!menu.matches("[data-action-menu]") || event.newState !== "open") return;
  requestAnimationFrame(() => {
    if (!menu.matches(":popover-open")) return;
    placeActionMenu(menu);
    const choices = actionChoices(menu);
    const first = menu.hasAttribute("data-last") ? choices.at(-1) : choices[0];
    menu.removeAttribute("data-last");
    (first ?? menu).focus({ preventScroll: true });
    first?.scrollIntoView({ block: "nearest" });
  });
}, true);

document.addEventListener("toggle", (event) => {
  if (event.target.matches("[data-action-menu]") && event.newState === "closed") {
    resumeRead(event.target.closest("#content"));
  }
}, true);

// Do not leave a floating list behind after scrolling its row out of view.
document.addEventListener("scroll", (event) => {
  const menu = document.querySelector("[data-action-menu]:popover-open");
  if (menu && !menu.contains(event.target)) menu.hidePopover();
}, true);
window.addEventListener("resize", () => {
  const menu = document.querySelector("[data-action-menu]:popover-open");
  if (menu) placeActionMenu(menu);
});

document.addEventListener("keydown", (event) => {
  const key = event.key;
  const trigger = event.target.closest('button[aria-haspopup="menu"]');
  if (trigger && (key === "ArrowUp" || key === "ArrowDown")) {
    event.preventDefault();
    const menu = trigger.popoverTargetElement;
    menu.toggleAttribute("data-last", key === "ArrowUp");
    trigger.click();
    return;
  }
  const menu = event.target.closest("[data-action-menu]");
  if (!menu) return;
  // Let Tab continue from the trigger in the direction requested.
  if (key === "Tab" || key === "Escape") {
    if (key === "Escape") event.preventDefault();
    dismissActionMenu(menu);
    return;
  }
  if (key === " " && event.target.matches("a")) {
    event.preventDefault();
    event.target.click();
    return;
  }
  const choices = actionChoices(menu);
  if (!choices.length) return;
  const current = choices.indexOf(event.target);
  let next;
  switch (key) {
    case "Home": next = 0; break;
    case "End": next = choices.length - 1; break;
    case "ArrowDown": next = (current + 1) % choices.length; break;
    case "ArrowUp": next = current > 0 ? current - 1 : choices.length - 1; break;
    default: return;
  }
  event.preventDefault();
  choices[next]?.focus();
});

document.addEventListener("pointerover", (event) => {
  if (event.pointerType !== "mouse") return;
  const item = event.target.closest('[data-action-menu] [role="menuitem"]:not(:disabled, [inert])');
  item?.focus({ preventScroll: true });
});

// Restore focus *before* a question opens so Cancel returns to the row,
// never to a hidden menu item. The POST itself stays on the item or dialog.
document.addEventListener("click", (event) => {
  const item = event.target.closest('[role="menuitem"]:not(:disabled, [inert])');
  const menu = item?.closest("[data-action-menu]");
  if (menu?.matches(":popover-open")) dismissActionMenu(menu);
}, true);
