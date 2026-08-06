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

    function open() {
      drawer.classList.remove("-translate-x-full");
      if (scrim) scrim.classList.remove("hidden");
    }
    function close() {
      drawer.classList.add("-translate-x-full");
      if (scrim) scrim.classList.add("hidden");
    }

    document.querySelectorAll("[data-drawer-open]").forEach(function (btn) {
      btn.addEventListener("click", open);
    });
    if (scrim) scrim.addEventListener("click", close);

    // Escape closes, because every overlay should. AGENTS.md 10.4.
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape") close();
    });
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
  }

  // Built with DOM calls rather than innerHTML: an upstream error message
  // reaches this panel verbatim, and it is not trusted markup.
  // Which runs the reader has opened. In memory rather than storage: it is view
  // state for this page, not something worth remembering.
  var expanded = {};

  // The Lucide chevron, matching the set the server renders from, so the panel
  // does not introduce a second visual vocabulary.
  var CHEVRON =
    '<svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" ' +
    'fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" ' +
    'stroke-linejoin="round" aria-hidden="true"><path d="m9 18 6-6-6-6"/></svg>';

  // The class comes from the server alongside the outcome, so this is the same
  // mapping the server-rendered badges use rather than a second copy to keep in
  // step. The fallback covers a run recorded before the field existed.
  // The badge sits in a fixed-width slot rather than being fixed-width itself.
  // Outcome words differ in length, from "ok" to "timed out", so a pill sized
  // to its text pushes every title to a different place and the column reads as
  // ragged. Widening the pill instead would leave "ok" floating in a box.
  function badgeFor(item) {
    var slot = document.createElement("span");
    slot.className = "w-20 flex-none";

    var el = document.createElement("span");
    el.className = "k-badge " + (item.badge || "k-badge-idle");
    el.textContent = item.outcome || "running";

    slot.appendChild(el);
    return slot;
  }

  function runRow(r) {
    var li = document.createElement("li");
    var steps = r.steps || [];
    var open = !!expanded[r.id];

    // Only a run with steps is a disclosure. A single-request run has nothing
    // to reveal, and a control that opens to nothing is worse than none.
    var head = document.createElement(steps.length ? "button" : "div");
    head.className = "flex w-full items-center gap-3 px-4 py-2 text-left text-sm md:px-6";

    if (steps.length) {
      head.type = "button";
      head.className += " hover:bg-muted";
      head.setAttribute("aria-expanded", open ? "true" : "false");
      head.addEventListener("click", function () {
        expanded[r.id] = !expanded[r.id];
        renderRuns();
      });
    }

    head.appendChild(badgeFor(r));

    var name = document.createElement("span");
    name.className = "k-ident min-w-0 flex-1 truncate";
    name.textContent = r.request;
    head.appendChild(name);

    head.appendChild(timeCell(r));

    // The chevron's slot exists whether or not there is a chevron in it, so a
    // run with no steps lines up with one that has them. Reserving the space is
    // what stops the whole column shifting as runs come and go.
    var chev = document.createElement("span");
    chev.className = "w-3.5 flex-none text-muted-foreground";
    if (steps.length) {
      // Points where it will go: right when closed, down when open.
      chev.style.transform = open ? "rotate(90deg)" : "";
      chev.innerHTML = CHEVRON;
    }
    head.appendChild(chev);
    li.appendChild(head);

    // A failure on a run with no steps has nowhere else to go, and it is the
    // reason someone looked, so it stays visible rather than hidden.
    if (r.message && !steps.length) {
      var msg = document.createElement("div");
      msg.className = "k-help px-4 pb-2 md:px-6";
      msg.textContent = r.message;
      li.appendChild(msg);
    }

    if (open && steps.length) {
      li.appendChild(stepList(steps));
    }
    return li;
  }

  function stepList(steps) {
    var ul = document.createElement("ul");
    ul.className = "border-t border-border";

    steps.forEach(function (s) {
      var item = document.createElement("li");
      item.className = "flex items-start gap-3 py-1.5 pl-10 pr-4 text-sm md:pl-14 md:pr-6";

      item.appendChild(badgeFor(s));

      var body = document.createElement("div");
      body.className = "min-w-0 flex-1";

      var name = document.createElement("div");
      name.className = "k-ident truncate";
      name.textContent = s.request;
      body.appendChild(name);

      if (s.message) {
        var msg = document.createElement("div");
        msg.className = "k-help mt-0.5";
        msg.textContent = s.message;
        body.appendChild(msg);
      }
      item.appendChild(body);

      item.appendChild(timeCell(s));

      // The parent row ends with a chevron slot, so a step row needs the same
      // empty slot or its time column sits a chevron's width further right and
      // the two stop lining up.
      var pad = document.createElement("span");
      pad.className = "w-3.5 flex-none";
      item.appendChild(pad);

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
  setInterval(function () {
    document.querySelectorAll("[data-since]").forEach(function (el) {
      el.textContent = secondsSince(el.dataset.since);
    });
  }, 1000);

  // Poll a run until it finishes. The id is the capability: holding it is what
  // permits fetching the result, so nothing else needs to be sent.
  // started is written only when the run is new. Resuming one after a reload
  // must not stamp it again: upsertRun merges over the stored record, so
  // rewriting the field throws away when the run actually began and the counter
  // starts from zero every time the page is refreshed.
  function trackRun(id, request, started) {
    var seed = { id: id, request: request, outcome: "running", done: false };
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
  function askConfirm(question, destructive) {
    return new Promise(function (resolve) {
      var dlg = document.createElement("dialog");
      dlg.className = "k-dialog k-overlay";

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
      go.textContent = destructive ? "Delete" : "Continue";

      actions.appendChild(cancel);
      actions.appendChild(go);
      dlg.appendChild(actions);
      document.body.appendChild(dlg);

      function close(answer) {
        dlg.close();
        dlg.remove();
        resolve(answer);
      }
      cancel.addEventListener("click", function () {
        close(false);
      });
      go.addEventListener("click", function () {
        close(true);
      });
      // Escape and the backdrop both mean no, the safe answer.
      dlg.addEventListener("cancel", function (e) {
        e.preventDefault();
        close(false);
      });
      dlg.addEventListener("click", function (e) {
        if (e.target === dlg) close(false);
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
        askConfirm(el.getAttribute("data-confirm"), destructive).then(function (ok) {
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
        return;
      }
      scroller.scrollTop = keep;
    });
  }

  // --- Wiring --------------------------------------------------------------

  function init() {
    initScroll();
    initTheme();
    initDrawer();
    initRunPanel();
    initConfirm();
    renderRuns();

    // The server answers an action with the run id before the work finishes,
    // so the browser can record it and still find the run after a reload.
    document.body.addEventListener("klyft:run-started", function (e) {
      if (e.detail && e.detail.id) {
        trackRun(e.detail.id, e.detail.request, new Date().toISOString());
      }
    });

    // Resume anything that was still running when the page was last closed.
    loadRuns()
      .filter(function (r) {
        return !r.done;
      })
      .forEach(function (r) {
        // No timestamp: keep the one already stored.
        trackRun(r.id, r.request);
      });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
