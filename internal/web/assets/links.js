// Remember only the origin, never a path, query or fragment. localStorage
// already scopes these preferences to the current klyft origin.
(() => {
  "use strict";
  const dialog = document.getElementById("external-link");
  if (!dialog) return;
  const key = "klyft-trusted-links";
  const reset = document.querySelector("[data-reset-links]");
  const allowAll = dialog.querySelector("[data-allow-all]");
  const trustSite = dialog.querySelector("[data-trust-site]");
  const openLink = dialog.querySelector("[data-open-link]");
  let destination;

  function permissions() {
    try {
      const sites = JSON.parse(localStorage.getItem(key));
      if (Array.isArray(sites)) return new Set(sites.filter(site => typeof site === "string"));
    } catch {
      // Storage may be blocked or its contents damaged. Ask again.
    }
    return new Set();
  }

  function updateReset() {
    reset.hidden = permissions().size === 0;
  }

  function save(sites) {
    try {
      if (sites.size) localStorage.setItem(key, JSON.stringify([...sites]));
      else localStorage.removeItem(key);
    } catch {
      // Opening this link still works even if the preference cannot persist.
    }
    updateReset();
  }

  function updateChoices() {
    trustSite.hidden = allowAll.checked;
    openLink.textContent = allowAll.checked ? "Allow all external links and open" : "Open once";
  }

  function follow(event) {
    const link = event.target.closest("a[data-config-link]");
    if (!link || (event.type === "auxclick" && event.button !== 1)) return;
    if (link.origin === location.origin) return;
    event.preventDefault();
    if (dialog.open || !["http:", "https:"].includes(link.protocol) || !link.host) return;
    const url = new URL(link.href);
    const sites = permissions();
    if (sites.has("*") || sites.has(url.origin)) {
      window.open(url.href, "_blank", "noopener,noreferrer");
      return;
    }
    destination = url;
    trustSite.textContent = `Trust ${url.host} and open`;
    dialog.querySelector("[data-external-host]").textContent = url.host;
    dialog.querySelector("#external-destination").textContent = url.href;
    allowAll.checked = false;
    updateChoices();
    dialog.showModal();
  }

  document.addEventListener("click", follow);
  document.addEventListener("auxclick", follow);
  allowAll.addEventListener("change", updateChoices);
  dialog.addEventListener("click", event => {
    if (event.target !== trustSite && event.target !== openLink) return;
    if (allowAll.checked) save(new Set(["*"]));
    else if (event.target === trustSite) save(permissions().add(destination.origin));
    window.open(destination.href, "_blank", "noopener,noreferrer");
    dialog.close();
  });
  reset.addEventListener("click", () => {
    save(new Set());
    if (reset.hidden) document.querySelector("[data-theme-toggle]").focus();
  });
  window.addEventListener("storage", updateReset);
  window.addEventListener("pageshow", updateReset);
  updateReset();
})();
