// A private value lives only in this page's closure after its first explicit
// claim. Polling, prefetching and loading Results must leave it untouched.
(() => {
  "use strict";
  for (const row of document.querySelectorAll("[data-result]")) {
    const field = row.querySelector("[data-value]");
    const copy = row.querySelector("[data-copy]");
    if (!copy) continue;
    const reveal = row.querySelector("[data-reveal]");
    const status = row.querySelector('[role="status"]');
    const hint = row.querySelector("[data-hint]");
    const mask = field.textContent;
    const showLabel = reveal?.title;
    let value = reveal ? null : field.textContent;
    let visible = false;
    let busy = false;
    let expired = false;
    let reset;

    function show(showing) {
      visible = showing;
      field.textContent = visible ? value : mask;
      if (visible) field.removeAttribute("aria-label");
      else field.setAttribute("aria-label", "Hidden");
      reveal.title = visible ? reveal.dataset.hide : showLabel;
      reveal.setAttribute("aria-label", reveal.title);
      reveal.firstElementChild.hidden = visible;
      reveal.lastElementChild.hidden = !visible;
    }

    function unavailable() {
      expired = true;
      value = null;
      field.textContent = "";
      row.querySelector("[data-actions]").hidden = true;
      hint.hidden = true;
      status.classList.remove("sr-only");
      status.textContent = "This value is no longer available.";
    }

    async function claim() {
      const response = await fetch(row.dataset.claim, { method: "POST", cache: "no-store", redirect: "error" });
      if (response.status === 410) {
        unavailable();
        return;
      }
      if (!response.ok) throw new Error("Claim failed");
      const text = await response.text();
      if (!expired) value = text;
    }

    function resetFeedback() {
      copy.firstElementChild.hidden = false;
      copy.lastElementChild.hidden = true;
      status.textContent = "";
      status.classList.remove("sr-only");
    }

    async function activate(button) {
      if (busy || expired) return;
      clearTimeout(reset);
      resetFeedback();
      if (button === copy && !navigator.clipboard?.writeText) {
        status.textContent = reveal ? "Clipboard unavailable. Reveal and copy manually." : "Select the value to copy it manually.";
        return;
      }
      busy = true;
      button.setAttribute("aria-busy", "true");
      try {
        if (value === null) await claim();
        if (value === null) return;
        if (button === reveal) {
          show(!visible);
          return;
        }
        await navigator.clipboard.writeText(value);
        if (expired) return;
        copy.firstElementChild.hidden = true;
        copy.lastElementChild.hidden = false;
        status.classList.add("sr-only");
        status.textContent = "Copied";
        reset = setTimeout(resetFeedback, 1800);
      } catch {
        if (expired) return;
        // Permission loss or a browser requiring a fresh user gesture can
        // reject a write after the server has already handed off the value.
        status.textContent = value === null ? "Could not retrieve this value. Try again."
          : reveal ? "Copy failed. Try again or reveal and copy manually." : "Copy failed. Select the value to copy manually.";
      } finally {
        button.removeAttribute("aria-busy");
        busy = false;
      }
    }

    if (reveal && typeof navigator.clipboard?.writeText !== "function") copy.hidden = true;
    else copy.addEventListener("click", () => activate(copy));
    if (!reveal) continue;
    reveal.addEventListener("click", () => activate(reveal));
    window.addEventListener("pagehide", () => {
      clearTimeout(reset);
      if (value !== null || busy) unavailable();
    });
  }
})();
