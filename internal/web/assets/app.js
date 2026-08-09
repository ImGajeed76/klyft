// klyft's client behaviour.
//
// Deliberately small. The server owns every expression, every validation and
// every decision about what to render; this file only handles things that are
// genuinely local to a browser tab: which theme you prefer, whether a drawer is
// open, and the history of runs this browser started.
//
// No framework. htmx posts and swaps; everything below is plain DOM.
(function () {
  "use strict";

  var THEME_KEY = "klyft-theme";
  var RUNS_KEY = "klyft-runs";
  var RUNS_MAX = 100;

  // --- Theme ---------------------------------------------------------------

  function currentTheme() {
    return document.documentElement.classList.contains("dark") ? "dark" : "light";
  }

  function applyTheme(theme) {
    document.documentElement.classList.toggle("dark", theme === "dark");
    try {
      localStorage.setItem(THEME_KEY, theme);
    } catch (e) {
      // Private mode. The cookie below still carries the preference.
    }
    // Tell the server too, so the next page renders the right theme directly
    // rather than flashing while this script corrects it.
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

  // --- Navigation drawer ---------------------------------------------------

  function initDrawer() {
    var drawer = document.querySelector("[data-drawer]");
    var scrim = document.querySelector("[data-drawer-scrim]");
    if (!drawer) return;

    var triggers = document.querySelectorAll("[data-drawer-open]");

    // A closed drawer is off screen by a transform, so it keeps its place in
    // the tab order: without inert, a keyboard user below the breakpoint tabs
    // through navigation they cannot see. Above it the drawer is the real
    // sidebar and must stay reachable, which is what the trigger tests.
    function offCanvas() {
      return triggers.length > 0 && triggers[0].offsetParent !== null;
    }

    function setOpen(open) {
      drawer.classList.toggle("-translate-x-full", !open);
      if (scrim) scrim.classList.toggle("hidden", !open);
      drawer.inert = offCanvas() && !open;
      triggers.forEach(function (btn) {
        btn.setAttribute("aria-expanded", open ? "true" : "false");
      });
    }

    function open() {
      setOpen(true);
      var first = drawer.querySelector("a, button");
      if (first) first.focus();
    }

    function close() {
      var wasOpen = !drawer.classList.contains("-translate-x-full");
      setOpen(false);
      // Back where it came from, or the next Tab starts from the top of the
      // document instead of where the reader was.
      if (wasOpen && triggers.length > 0 && offCanvas()) triggers[0].focus();
    }

    triggers.forEach(function (btn) {
      btn.setAttribute("aria-controls", drawer.id || "sidebar");
      btn.addEventListener("click", open);
    });
    if (scrim) scrim.addEventListener("click", close);

    // Escape closes, because every overlay should. AGENTS.md 10.4.
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape") close();
    });

    setOpen(false);
    // The breakpoint decides whether the drawer is off canvas at all, and it
    // moves when the window does.
    window.addEventListener("resize", function () {
      drawer.inert = offCanvas() && drawer.classList.contains("-translate-x-full");
    });
  }

  // --- Dialogs ---------------------------------------------------------------

  // openDialog creates a modal and dismisses it on Escape or a backdrop click.
  //
  // One helper rather than a dialog per caller: every way out has to agree on
  // what dismissal does, and a second hand-wired copy is where they stop
  // agreeing.
  //
  // onDismiss gets false for a dismissal and true only when a caller closes
  // deliberately, so a question dialog treats every escape hatch as the safe
  // answer.
  function openDialog(onDismiss) {
    var dlg = document.createElement("dialog");
    dlg.className = "k-dialog k-overlay";

    function close(answer) {
      dlg.close();
      dlg.remove();
      if (onDismiss) onDismiss(answer === true);
    }

    dlg.addEventListener("cancel", function (e) {
      e.preventDefault();
      close(false);
    });
    dlg.addEventListener("click", function (e) {
      if (e.target === dlg) close(false);
    });

    document.body.appendChild(dlg);
    return { el: dlg, close: close };
  }

  // --- Run panel -----------------------------------------------------------

  function panelParts() {
    return {
      toggle: document.querySelector("[data-runpanel-toggle]"),
      body: document.querySelector("[data-runpanel-body]"),
      list: document.querySelector("[data-runpanel-list]"),
      empty: document.querySelector("[data-runpanel-empty]"),
      count: document.querySelector("[data-runpanel-count]"),
      chevron: document.querySelector("[data-runpanel-chevron]"),
    };
  }

  function setPanelOpen(open) {
    var p = panelParts();
    if (!p.body || !p.toggle) return;
    p.body.classList.toggle("hidden", !open);
    p.toggle.setAttribute("aria-expanded", open ? "true" : "false");
    if (p.chevron) p.chevron.style.transform = open ? "rotate(90deg)" : "";

    // Told to the server so the next page renders at this height already. A
    // panel that opens itself after first paint moves what is above it.
    document.cookie =
      "klyft-runs-open=" + (open ? "1" : "0") +
      "; path=/; max-age=31536000; samesite=strict" +
      (location.protocol === "https:" ? "; secure" : "");
  }

  function initRunPanel() {
    var p = panelParts();
    if (!p.toggle) return;
    p.toggle.addEventListener("click", function () {
      setPanelOpen(p.body.classList.contains("hidden"));
    });
  }

  // --- Run history ---------------------------------------------------------
  //
  // Stored in this browser, keyed by run id and upserted, because an
  // acknowledgement can be lost and the same run refetched. Metadata only: no
  // inputs and no response bodies, since nothing declares what in a response is
  // sensitive.

  function loadRuns() {
    try {
      var raw = localStorage.getItem(RUNS_KEY);
      return raw ? JSON.parse(raw) : [];
    } catch (e) {
      return [];
    }
  }

  function saveRuns(runs) {
    try {
      localStorage.setItem(RUNS_KEY, JSON.stringify(runs.slice(0, RUNS_MAX)));
    } catch (e) {
      // Storage full or blocked. The panel still works for this page load.
    }
  }

  function upsertRun(run) {
    var runs = loadRuns();
    var i = runs.findIndex(function (r) {
      return r.id === run.id;
    });
    if (i >= 0) {
      runs[i] = Object.assign(runs[i], run);
    } else {
      runs.unshift(run);
    }
    saveRuns(runs);
    renderRuns();
  }


  function renderRuns() {
    var p = panelParts();
    if (!p.list) return;

    var runs = loadRuns();
    var active = runs.filter(function (r) {
      return !r.done;
    }).length;

    if (p.count) {
      p.count.textContent = runs.length === 0
        ? "none yet"
        : active > 0
          ? active + " running"
          : runs.length + (runs.length === 1 ? " run" : " runs");
    }
    if (p.empty) p.empty.classList.toggle("hidden", runs.length > 0);

    p.list.textContent = "";
    runs.forEach(function (r) {
      p.list.appendChild(runRow(r));
    });
    startTicking();
  }

  function icon(name) {
    var tpl = document.querySelector("[data-runpanel-icons]");
    var found = tpl && tpl.content.querySelector('[data-icon="' + name + '"] svg');
    return found ? found.cloneNode(true) : null;
  }

  // Fixed width whether or not it is filled, so the column does not shift as
  // runs come and go.
  function slot(width, el) {
    var span = document.createElement("span");
    span.className = width + " flex-none text-muted-foreground";
    if (el) span.appendChild(el);
    return span;
  }

  // A server run's class arrives with its outcome; the browser picks one only
  // for the runs it records itself. An empty class is the neutral badge, which
  // k-badge alone already carries.
  function badgeFor(item) {
    // A fixed-width slot rather than a fixed-width pill. Outcome words run from
    // "ok" to "timed out", so a pill sized to its text puts every title in a
    // different place, and widening the pill leaves "ok" floating in a box.
    var slot = document.createElement("span");
    slot.className = "w-20 flex-none";

    var el = document.createElement("span");
    el.className = item.badge ? "k-badge " + item.badge : "k-badge";
    el.textContent = item.outcome || "running";

    slot.appendChild(el);
    return slot;
  }

  // What to call a run or one of its steps: what its config named it, or the
  // request id when it named nothing. Applies to both, which is why it takes
  // neither.
  function runLabel(item) {
    return item.title || item.request;
  }

  // Not stored: which row is open is where someone is looking now, not state to
  // restore days later.
  var expanded = {};

  // Whether a single request recorded anything worth opening. The elapsed time
  // is deliberately not counted: the row already shows it, so a button that
  // opened a dialog to repeat it would be a button that leads nowhere.
  function hasRunDetails(r) {
    return (r.details || []).length > 0 || !!r.message;
  }

  // isKlyft asks the server rather than guessing from the plan: a klyft has no
  // plan yet between starting and its first poll, and an empty plan is valid.
  // The fallback covers a run recorded before the field existed.
  function isKlyft(r) {
    return r.kind ? r.kind === "klyft" : (r.steps || []).length > 0;
  }

  // runRow draws one row. A klyft expands to the requests it ran; a request
  // opens its own details, which is the only thing that has any.
  //
  // The row's click target is a button stretched behind the cells rather than
  // wrapped around them. A klyft's result link has to sit among the cells, and
  // HTML has no way to put one control inside another.
  function runRow(r) {
    var li = document.createElement("li");
    var klyft = isKlyft(r);
    var steps = r.steps || [];
    var open = !!expanded[r.id];
    var opens = klyft || hasRunDetails(r);
    var nameID = "run-name-" + r.id;

    // The button fills this, not the whole li: the requests a klyft expands to
    // sit below, and a click target stretched over them would eat their clicks.
    var band = document.createElement("div");
    band.className = "relative" + (opens ? " hover:bg-muted" : "");
    if (opens) band.appendChild(runHead(r, klyft, open, nameID));

    // Over the button, and inert, so a click anywhere but the result link
    // reaches the row.
    var row = document.createElement("div");
    row.className =
      "pointer-events-none relative flex items-center gap-3 px-4 py-2 text-sm md:px-6";

    row.appendChild(badgeFor(r));

    // What kind of row this is, before anything is read: nothing else on the
    // row says which.
    row.appendChild(slot("w-4", klyft ? icon("klyft") : null));

    var name = document.createElement("span");
    name.id = nameID;
    name.className = "min-w-0 flex-1 truncate " + (r.title ? "" : "k-ident");
    name.textContent = runLabel(r);
    row.appendChild(name);

    row.appendChild(slot("w-7", r.result ? resultLink(r) : null));
    row.appendChild(timeCell(r));

    var chev = null;
    if (opens) {
      chev = icon("chevron");
      // Down while the requests are showing, right while they are not.
      if (chev && klyft && open) chev.style.transform = "rotate(90deg)";
    }
    row.appendChild(slot("w-3.5", chev));
    band.appendChild(row);
    li.appendChild(band);

    // A failure is the reason someone looked, so it stays on the row rather
    // than only behind a click.
    if (r.message) {
      var msg = document.createElement("div");
      msg.className = "k-help px-4 pb-2 md:px-6";
      msg.textContent = r.message;
      li.appendChild(msg);
    }

    if (open && klyft) li.appendChild(stepList(steps, stepListID(r.id)));
    return li;
  }

  // runHead is the row's click target, filling it from behind. It shows no text
  // of its own, so it borrows the row's name for one.
  function runHead(r, klyft, open, nameID) {
    var head = document.createElement("button");
    head.type = "button";
    head.className = "absolute inset-0 w-full";
    head.dataset.runHead = r.id;
    head.setAttribute("aria-labelledby", nameID);

    if (klyft) {
      head.setAttribute("aria-expanded", open ? "true" : "false");
      head.setAttribute("aria-controls", stepListID(r.id));
      head.addEventListener("click", function () {
        expanded[r.id] = !expanded[r.id];
        // Re-rendering replaces this button, so focus has to be put back.
        renderRuns();
        refocusRun(r.id);
      });
    } else {
      head.setAttribute("aria-haspopup", "dialog");
      head.addEventListener("click", function () {
        showRunDetails(r);
      });
    }
    return head;
  }

  // resultLink leaves the panel for what the klyft's meta recorded. The only
  // thing on a row that is not the row.
  function resultLink(r) {
    var ic = icon("result");
    if (!ic) return null;

    // A sized box rather than padding: an inline anchor takes its height from
    // the line and would reach into the rows above and below, where its click
    // target has no business being.
    var a = document.createElement("a");
    a.href = r.result;
    a.className =
      "pointer-events-auto inline-flex h-7 w-7 items-center justify-center rounded " +
      "text-muted-foreground hover:bg-muted hover:text-foreground";
    // Named after the run, the way the row button beside it is. Every link
    // saying only "See results" gives a screen reader a list of identical
    // controls with nothing to tell them apart.
    a.setAttribute("aria-label", "See results for " + runLabel(r));
    a.appendChild(ic);
    return a;
  }

  // stepListID is built at both ends of the aria-controls reference, so it lives
  // in one place or the reference dangles.
  function stepListID(runID) {
    return "run-steps-" + runID;
  }

  // refocusRun puts focus back on a row that a re-render replaced.
  function refocusRun(id) {
    var head = document.querySelector('[data-run-head="' + id + '"]');
    if (head && head.tagName === "BUTTON") head.focus();
  }

  // The requests a klyft ran, is running, or has still to run.
  function stepList(steps, id) {
    var ul = document.createElement("ul");
    ul.className = "border-t border-border";
    ul.id = id;

    steps.forEach(function (s) {
      var item = document.createElement("li");
      var opens = hasRunDetails(s);

      var row = document.createElement(opens ? "button" : "div");
      row.className =
        "flex w-full items-start gap-3 py-1.5 pl-10 pr-4 text-left text-sm md:pl-14 md:pr-6";
      if (opens) {
        row.type = "button";
        row.className += " hover:bg-muted";
        row.setAttribute("aria-haspopup", "dialog");
        row.addEventListener("click", function () {
          showRunDetails(s);
        });
      }

      row.appendChild(badgeFor(s));
      // Empty, same width: a request's name sits the same distance from its
      // badge whether it is nested or not.
      row.appendChild(slot("w-4", null));

      var body = document.createElement("div");
      body.className = "min-w-0 flex-1";

      var name = document.createElement("div");
      name.className = "truncate " + (s.title ? "" : "k-ident");
      name.textContent = runLabel(s);
      body.appendChild(name);

      if (s.message) {
        var msg = document.createElement("div");
        msg.className = "k-help mt-0.5";
        msg.textContent = s.message;
        body.appendChild(msg);
      }
      row.appendChild(body);
      row.appendChild(timeCell(s));

      row.appendChild(slot("w-3.5", opens ? icon("chevron") : null));

      item.appendChild(row);
      ul.appendChild(item);
    });
    return ul;
  }



  // timeCell renders how long something took, or how long it has been going.
  //
  // A fixed-width tabular column so every row's time lands in the same place:
  // ragged times at the end of variable-width names are unreadable as a set,
  // and the whole point of showing them is comparing them.
  //
  // Deliberately not a start time. "Started at 18:04:11" makes a reader do the
  // arithmetic against a clock they cannot see; a counter answers the actual
  // question, which is how long this has been going.
  function timeCell(r) {
    var el = document.createElement("span");
    el.className = "k-help w-14 flex-none text-right tabular-nums";

    if (r.elapsed) {
      // Finished: the server's own measurement, to the millisecond.
      el.textContent = r.elapsed;
      return el;
    }
    if (r.started) {
      el.dataset.since = r.started;
      el.textContent = secondsSince(r.started);
    }
    return el;
  }

  // detailPairs is what one request did.
  //
  // The message joins the config's own pairs rather than getting a shape of its
  // own: to a reader they are all just facts about what happened.
  function detailPairs(item) {
    var pairs = (item.details || []).slice();
    if (item.message) pairs.push({ name: "message", value: item.message });
    return pairs;
  }

  function pairList(pairs) {
    var list = document.createElement("dl");
    list.className = "divide-y divide-border text-sm";

    pairs.forEach(function (d) {
      var row = document.createElement("div");
      row.className = "flex items-start justify-between gap-4 py-2";

      var dt = document.createElement("dt");
      dt.className = "k-label flex-none text-muted-foreground";
      dt.textContent = d.name;

      // wrap-anywhere, because these are upstream identifiers. A task id runs
      // past the dialog's edge and gets clipped otherwise, and the end of it is
      // the part that distinguishes one run from another.
      var dd = document.createElement("dd");
      dd.className = "k-ident min-w-0 text-right wrap-anywhere";
      dd.textContent = d.value;

      row.appendChild(dt);
      row.appendChild(dd);
      list.appendChild(row);
    });
    return list;
  }

  // showRunDetails opens what the config chose to record about one request,
  // whether it ran on its own or inside a klyft.
  //
  // A dialog rather than an inline disclosure: the panel is a strip at the
  // bottom of the viewport, so expanding arbitrary pairs there pushes the list
  // around and leaves a couple of hundred pixels to read in.
  //
  // Built with DOM calls, never innerHTML: every value here came from an
  // upstream response and is not trusted markup.
  function showRunDetails(r) {
    var modal = openDialog();
    var dlg = modal.el;

    var head = document.createElement("div");
    head.className = "mb-4 flex items-start gap-3";
    head.appendChild(badgeFor(r));

    var name = document.createElement("div");
    name.className = "min-w-0 flex-1";
    var title = document.createElement("div");
    title.className = "font-medium";
    title.textContent = runLabel(r);
    name.appendChild(title);
    // The request id stays visible even when a title replaced it in the row:
    // when something fails, which definition to open is what a reader needs.
    if (r.title) {
      var id = document.createElement("div");
      id.className = "k-ident k-help";
      id.textContent = r.request;
      name.appendChild(id);
    }
    head.appendChild(name);
    dlg.appendChild(head);

    var pairs = detailPairs(r);
    if (r.elapsed) pairs.push({ name: "took", value: r.elapsed });
    if (pairs.length) dlg.appendChild(pairList(pairs));

    var actions = document.createElement("div");
    actions.className = "mt-5 flex justify-end";
    var close = document.createElement("button");
    close.type = "button";
    close.className = "k-btn k-btn-quiet";
    close.textContent = "Close";
    close.addEventListener("click", function () {
      modal.close();
    });
    actions.appendChild(close);
    dlg.appendChild(actions);

    dlg.showModal();
    close.focus();
  }

  // markLost closes out a run whose outcome the server can no longer supply.
  //
  // Only when it was still running: a run that already finished has its answer
  // recorded here, and the later 404 is just the server forgetting a thing it
  // no longer owes anyone.
  function markLost(id) {
    var runs = loadRuns();
    var i = runs.findIndex(function (r) {
      return r.id === id;
    });
    if (i < 0 || runs[i].done) return;

    runs[i].done = true;
    runs[i].outcome = "lost";
    runs[i].badge = "k-badge-warn";
    runs[i].message = "The server restarted or forgot this run; whether it finished is unknown.";
    saveRuns(runs);
    renderRuns();
  }

  // secondsSince renders whole seconds, which is all a running counter needs.
  // Milliseconds ticking here would be movement without information.
  function secondsSince(iso) {
    var start = new Date(iso).getTime();
    if (isNaN(start)) return "";
    return Math.max(0, Math.round((Date.now() - start) / 1000)) + "s";
  }

  // One timer for the whole panel rather than one per row, so the counters stay
  // in step with each other and nothing has to be cancelled when a row is
  // replaced: re-rendering simply drops the old elements and this finds the new
  // ones.
  //
  var ticker = null;

  function tick() {
    var counting = document.querySelectorAll("[data-since]");
    counting.forEach(function (el) {
      el.textContent = secondsSince(el.dataset.since);
    });
    if (counting.length === 0) {
      clearInterval(ticker);
      ticker = null;
    }
  }

  function startTicking() {
    if (ticker === null && document.querySelector("[data-since]")) {
      ticker = setInterval(tick, 1000);
    }
  }

  // Poll a run until it finishes. The id is the capability: holding it is what
  // permits fetching the result, so nothing else needs to be sent.
  // started is written only when the run is new. Resuming one after a reload
  // must not stamp it again: upsertRun merges over the stored record, so
  // rewriting the field throws away when the run actually began and the counter
  // starts from zero every time the page is refreshed.
  function trackRun(id, request, started, kind) {
    var seed = {
      id: id, request: request, kind: kind, outcome: "running", done: false,
    };
    if (started) seed.started = started;
    upsertRun(seed);
    setPanelOpen(true);

    var attempts = 0;
    (function poll() {
      attempts++;
      fetch("/runs/" + encodeURIComponent(id))
        .then(function (res) {
          return res.ok ? res.json() : null;
        })
        .then(function (run) {
          if (!run) {
            // The server has no record of it. Either it was collected after
            // finishing, which is ordinary, or the process restarted mid-run
            // and the outcome is simply gone: runs live in memory, by design.
            //
            // Either way the row must stop claiming to be running. A spinner
            // that never resolves is worse than saying the answer was lost,
            // because it invites someone to keep waiting for it.
            markLost(id);
            return;
          }
          upsertRun(run);
          if (!run.done && attempts < 600) {
            setTimeout(poll, 1000);
          }
        })
        .catch(function () {
          if (attempts < 600) setTimeout(poll, 2000);
        });
    })();
  }

  // --- Confirmations -------------------------------------------------------
  //
  // A mutating button asks first.

  // A real dialog rather than window.confirm. The browser's own is unstyleable,
  // says "localhost:55938 says", and cannot distinguish a destructive action
  // from a routine one, which is precisely the distinction that matters here.
  function askConfirm(question, label, destructive) {
    return new Promise(function (resolve) {
      // Escape and the backdrop resolve false through the helper, so the safe
      // answer is the one that needs no wiring here.
      var modal = openDialog(resolve);
      var dlg = modal.el;

      var text = document.createElement("p");
      text.className = "text-sm";
      // textContent, because this question is built from upstream data.
      text.textContent = question;
      dlg.appendChild(text);

      var actions = document.createElement("div");
      actions.className = "mt-5 flex justify-end gap-2";

      var cancel = document.createElement("button");
      cancel.type = "button";
      cancel.className = "k-btn k-btn-quiet";
      cancel.textContent = "Cancel";

      var go = document.createElement("button");
      go.type = "button";
      go.className = "k-btn " + (destructive ? "k-btn-destructive" : "k-btn-primary");
      // The button's own words, because klyft does not know what the action
      // does. A destructive style is an appearance, not a verb: the same one is
      // worn by a teardown, a rollback and a cancelled job.
      go.textContent = label || "Continue";

      actions.appendChild(cancel);
      actions.appendChild(go);
      dlg.appendChild(actions);

      cancel.addEventListener("click", function () {
        modal.close(false);
      });
      go.addEventListener("click", function () {
        modal.close(true);
      });

      dlg.showModal();
      // Focus the safe option, so a stray Enter cancels rather than fires.
      cancel.focus();
    });
  }

  function initConfirm() {
    document.addEventListener(
      "click",
      function (e) {
        var el = e.target.closest("[data-confirm]");
        if (!el || el.dataset.confirmed === "1") return;

        // Capture phase and always intercepted: htmx only ever sees the
        // replayed click, after the answer is known.
        e.preventDefault();
        e.stopPropagation();

        var destructive = el.classList.contains("k-btn-destructive");
        // An icon carries no text nodes, so this is the label alone. Empty on
        // a button that is nothing but an icon, which the fallback covers.
        var label = el.textContent.trim();
        askConfirm(el.getAttribute("data-confirm"), label, destructive).then(function (ok) {
          if (!ok) return;
          el.dataset.confirmed = "1";
          el.click();
          delete el.dataset.confirmed;
        });
      },
      true
    );
  }

  // --- Scroll ----------------------------------------------------------------
  //
  // The scroll container is #scroller, which htmx never swaps, so editing a
  // field leaves the position alone by construction rather than by restoring it
  // afterwards. What is left is the opposite problem: some swaps really are a
  // new surface, and arriving at one already scrolled halfway down is wrong.
  //
  // Which ones those are is declared by the markup, not guessed at here. A
  // control carrying data-scroll-top is saying "this changes where you are".
  // htmx swaps nothing on a 4xx or 5xx, and an action button asks for no swap
  // at all, so a refused action left the page identical to a successful one.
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

  // Recorded as a run, because that is where a reader already looks for what
  // happened. Marked local so it is never confused with one the server knows.
  function reportFailure(e, message) {
    var cfg = e.detail && e.detail.requestConfig;
    upsertRun({
      id: "local-" + Date.now() + "-" + Math.random().toString(36).slice(2, 8),
      request: (cfg && cfg.path) || "request",
      outcome: "error",
      badge: "k-badge-bad",
      done: true,
      message: message.slice(0, 300),
      started: new Date().toISOString(),
      elapsed: "",
    });
    setPanelOpen(true);
  }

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
    initDrawer();
    initRunPanel();
    initForget();
    initConfirm();
    initRequestErrors();
    renderRuns();

    // The server answers an action with the run id before the work finishes,
    // so the browser can record it and still find the run after a reload.
    document.body.addEventListener("klyft:run-started", function (e) {
      if (e.detail && e.detail.id) {
        trackRun(e.detail.id, e.detail.request, new Date().toISOString(), e.detail.kind);
      }
    });

    // Resume anything that was still running when the page was last closed.
    loadRuns()
      .filter(function (r) {
        return !r.done;
      })
      .forEach(function (r) {
        // No timestamp and no kind: keep what is already stored.
        trackRun(r.id, r.request, undefined, r.kind);
      });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
