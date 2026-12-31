(() => {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector(".search-page")) return;
  const LS = {
    get(k, d) { try { const v = localStorage.getItem("tb.list." + k); return v === null ? d : v; } catch (_) { return d; } },
    set(k, v) { try { localStorage.setItem("tb.list." + k, v); } catch (_) { /* приватный режим */ } },
  };
  // columns of custom fields are off until chosen
  const extraCols = () => { try { const v = JSON.parse(LS.get("cols", "[]")); return Array.isArray(v) ? v : []; } catch (_) { return []; } };
  const table = () => main.querySelector("[data-list-table]");
  const hiddenCols = () => { try { const v = JSON.parse(LS.get("hidden", "[]")); return Array.isArray(v) ? v : []; } catch (_) { return []; } };
  const boxes = () => [...main.querySelectorAll(".yt-tbl tbody:not(.collapsed) input.pick:not(:disabled)")];
  const checked = () => [...main.querySelectorAll(".yt-tbl input.pick:checked")];

  function apply() {
    const t = table();
    if (!t) return;
    const view = LS.get("view", "table") === "list" ? "list" : "table";
    const dens = LS.get("dens", "compact") === "detailed" ? "detailed" : "compact";
    const hid = hiddenCols();
    t.dataset.view = view;
    t.dataset.dens = dens;
    for (const c of ["state", "priority", "assignee", "sp", "updated"]) t.classList.toggle("hc-" + c, hid.includes(c));
    for (const b of main.querySelectorAll("[data-list-view]")) { const on = b.dataset.listView === view; b.classList.toggle("on", on); b.setAttribute("aria-pressed", String(on)); }
    for (const b of main.querySelectorAll("[data-list-dens]")) { const on = b.dataset.listDens === dens; b.classList.toggle("on", on); b.setAttribute("aria-pressed", String(on)); }
    for (const c of main.querySelectorAll("[data-list-col]")) c.checked = !hid.includes(c.dataset.listCol);
    const on = extraCols();
    for (const c of t.querySelectorAll("[data-col]")) c.hidden = !on.includes(c.dataset.col);
    for (const c of main.querySelectorAll("[data-list-xcol]")) c.checked = on.includes(c.dataset.listXcol);
  }
  apply();
  TB.hooks.push({ save() { return null; }, restore: apply });

  function syncAll() {
    const all = main.querySelector("[data-pick-all]");
    if (!all) return;
    const n = checked().length, total = boxes().length;
    all.checked = total > 0 && n === total;
    all.indeterminate = n > 0 && n < total;
  }
  // app.js пересчитывает панель
  function changed() {
    const any = main.querySelector(".yt-tbl input.pick");
    if (any) any.dispatchEvent(new Event("change", { bubbles: true }));
    else syncAll();
  }
  function clearSel() {
    const c = checked();
    c.forEach((x) => { x.checked = false; });
    lastBox = null;
    if (c.length) changed();
  }

  let lastBox = null;
  main.addEventListener("click", (e) => {
    const v = e.target.closest("[data-list-view]");
    if (v) { LS.set("view", v.dataset.listView); apply(); return; }
    const d = e.target.closest("[data-list-dens]");
    if (d) { LS.set("dens", d.dataset.listDens); apply(); return; }
    if (e.target.closest("[data-bulk-clear]")) { clearSel(); return; }
    if (e.target.closest("[data-bulk-assign]")) { assignToMe(); return; }
    const c = e.target.closest(".yt-tbl input.pick");
    if (!c) return;
    if (e.shiftKey && lastBox && lastBox !== c && lastBox.isConnected) {
      const all = boxes();
      const a = all.indexOf(lastBox), b = all.indexOf(c);
      if (a >= 0 && b >= 0) for (const x of all.slice(Math.min(a, b), Math.max(a, b) + 1)) x.checked = c.checked;
    }
    lastBox = c;
  });
  main.addEventListener("change", (e) => {
    const col = e.target.closest("[data-list-col]");
    if (col) {
      const hid = hiddenCols().filter((k) => k !== col.dataset.listCol);
      if (!col.checked) hid.push(col.dataset.listCol);
      LS.set("hidden", JSON.stringify(hid));
      apply();
      return;
    }
    const x = e.target.closest("[data-list-xcol]");
    if (x) {
      const on = extraCols().filter((k) => k !== x.dataset.listXcol);
      if (x.checked) on.push(x.dataset.listXcol);
      LS.set("cols", JSON.stringify(on));
      apply();
      return;
    }
    if (e.target.matches(".yt-tbl input.pick")) { syncAll(); return; }
    if (e.target.matches("[data-pick-all]")) {
      for (const x of boxes()) x.checked = e.target.checked;
      changed();
    }
  });

  function assignToMe() {
    const ids = checked().map((c) => Number(c.value));
    if (!ids.length) return;
    TB.run(TB.api("POST", "/api/v1/issues/bulk", { ids, assignee: TB.me }).catch((e) => {
      const f = e.data && e.data.failures;
      if (f && f.length) e.message = T("js.app.nothing_changed") + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
      throw e;
    }), T("js.app.assigned", ids.length));
  }

  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || e.defaultPrevented || document.querySelector(".combo, #keys-help")) return;
    const a = document.activeElement;
    if (a && (a.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName)) && !a.matches(".yt-tbl input.pick, [data-pick-all]")) return;
    if (checked().length) clearSel();
  });
})();
