// Counts the presses the server cannot see. Nothing is sent while the statistics are off.
(function () {
  "use strict";
  const on = () => document.body.hasAttribute("data-usage");
  let counts = {}, timer = 0;

  function send() {
    clearTimeout(timer);
    timer = 0;
    const batch = counts;
    counts = {};
    if (!on() || !Object.keys(batch).length) return;
    // keepalive: the press may be the one that leaves the page
    fetch("/api/v1/usage/counts", { method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ counts: batch }), keepalive: true }).catch(() => {});
  }
  function count(name) {
    if (!on()) return;
    counts[name] = Math.min((counts[name] || 0) + 1, 100);
    if (!timer) timer = setTimeout(send, 5000);
  }
  window.TBUsage = { count, send };
  window.addEventListener("pagehide", send);
  document.addEventListener("visibilitychange", () => { if (document.hidden) send(); });

  // capture: before the page's own handlers change what was pressed
  document.addEventListener("click", (e) => {
    const t = e.target;
    if (t.closest("[data-qf-id]")) count("use.quick_filter");
    const filters = t.closest(".yt-filters > summary");
    if (filters && !filters.parentElement.open) count("use.filters_popup");
    const group = t.closest("[data-group-mode]");
    if (group) count("use.group." + group.dataset.groupMode.replace(/^cf_.*/, "field"));
  }, true);

  const form = document.getElementById("dlg-issue");
  if (form) {
    let typed = false;
    form.addEventListener("input", () => { typed = true; });
    form.addEventListener("close", () => {
      if (typed && form.returnValue !== "ok") count("form.issue.dropped");
      typed = false;
    });
  }

  const toast = document.getElementById("toast");
  if (toast) new MutationObserver(() => { if (toast.classList.contains("bad")) count("error.shown"); })
    .observe(toast, { attributes: true, attributeFilter: ["class"] });

  const del = document.querySelector("[data-usage-delete]");
  if (del) del.addEventListener("click", async () => {
    if (!await TB.yes(t("js.app.usage_delete_confirm"))) return;
    try {
      await TB.api("DELETE", "/api/v1/usage");
      location.reload();
    } catch (e) { TB.say(e.message, true); }
  });
})();
