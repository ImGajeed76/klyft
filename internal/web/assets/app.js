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
  function runRow(r) {
    var li = document.createElement("li");
    li.className = "flex items-start gap-3 px-4 py-2 text-sm md:px-6";

    var badge = document.createElement("span");
    badge.className = "k-badge " + (OUTCOME_CLASS[r.outcome] || "k-badge-idle");
    badge.textContent = r.outcome || "running";
    li.appendChild(badge);

    var main = document.createElement("div");
    main.className = "min-w-0 flex-1";

    var name = document.createElement("div");
    name.className = "k-ident";
    name.textContent = r.request;
    main.appendChild(name);

    if (r.message) {
      var msg = document.createElement("div");
      msg.className = "k-help mt-0.5";
      msg.textContent = r.message;
      main.appendChild(msg);
    }
    li.appendChild(main);

    var when = document.createElement("span");
    when.className = "k-help flex-none";
    when.textContent = r.elapsed || timeOf(r.started);
    li.appendChild(when);

    return li;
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
