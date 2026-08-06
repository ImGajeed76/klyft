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

  var OUTCOME_CLASS = {
    ok: "k-badge-good",
    failed: "k-badge-bad",
    error: "k-badge-bad",
    "timed out": "k-badge-warn",
    skipped: "k-badge-idle",
    running: "k-badge-warn",
  };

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

  function badgeFor(outcome) {
    var el = document.createElement("span");
    el.className = "k-badge flex-none " + (OUTCOME_CLASS[outcome] || "k-badge-idle");
    el.textContent = outcome || "running";
    return el;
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

    head.appendChild(badgeFor(r.outcome));

    var name = document.createElement("span");
    name.className = "k-ident min-w-0 flex-1 truncate";
    name.textContent = r.request;
    head.appendChild(name);

    var when = document.createElement("span");
    when.className = "k-help flex-none";
    when.textContent = r.elapsed || timeOf(r.started);
    head.appendChild(when);

    if (steps.length) {
      var chev = document.createElement("span");
      chev.className = "flex-none text-muted-foreground";
      // Points where it will go: right when closed, down when open.
      chev.style.transform = open ? "rotate(90deg)" : "";
      chev.innerHTML = CHEVRON;
      head.appendChild(chev);
    }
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

      item.appendChild(badgeFor(s.outcome));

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

      var when = document.createElement("span");
      when.className = "k-help flex-none";
      when.textContent = s.elapsed || "";
      item.appendChild(when);

      ul.appendChild(item);
    });
    return ul;
  }

  function timeOf(iso) {
    if (!iso) return "";
    var d = new Date(iso);
    return isNaN(d.getTime()) ? "" : d.toLocaleTimeString();
  }

  // Poll a run until it finishes. The id is the capability: holding it is what
  // permits fetching the result, so nothing else needs to be sent.
  function trackRun(id, request) {
    upsertRun({ id: id, request: request, outcome: "running", done: false, started: new Date().toISOString() });
    setPanelOpen(true);

    var attempts = 0;
    (function poll() {
      attempts++;
      fetch("/runs/" + encodeURIComponent(id))
        .then(function (res) {
          // A collected run is forgotten by the server, so a 404 after we have
          // already recorded the outcome is expected, not an error.
          return res.ok ? res.json() : null;
        })
        .then(function (run) {
          if (!run) return;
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
  // A mutating button asks first. Intercepting in the capture phase means htmx
  // never sees the click when the answer is no.

  function initConfirm() {
    document.addEventListener(
      "click",
      function (e) {
        var el = e.target.closest("[data-confirm]");
        if (!el) return;
        if (!window.confirm(el.getAttribute("data-confirm"))) {
          e.preventDefault();
          e.stopPropagation();
        }
      },
      true
    );
  }

  // --- Wiring --------------------------------------------------------------

  function init() {
    initTheme();
    initDrawer();
    initRunPanel();
    initConfirm();
    renderRuns();

    // The server answers an action with the run id before the work finishes,
    // so the browser can record it and still find the run after a reload.
    document.body.addEventListener("klyft:run-started", function (e) {
      if (e.detail && e.detail.id) trackRun(e.detail.id, e.detail.request);
    });

    // Resume anything that was still running when the page was last closed.
    loadRuns()
      .filter(function (r) {
        return !r.done;
      })
      .forEach(function (r) {
        trackRun(r.id, r.request);
      });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
