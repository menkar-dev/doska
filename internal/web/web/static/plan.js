// Everything goes through POST /api/v1/sprints/{id}/plan (all or nothing). No auto-refresh while input.pick is set.
(function () {
  "use strict";
  const T = window.t, Tn = window.tn;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-plan]")) return;
  const root = () => main.querySelector("[data-plan]");
  const sprintID = () => root().dataset.sprintId;
  const sprintName = () => root().dataset.sprintName;
  const rows = (side) => [...main.querySelectorAll('[data-plan-list="' + side + '"] li.sp-row')];
  const sideOf = (row) => row.closest("[data-plan-side]").dataset.planSide;
  const boxOf = (row) => row.querySelector("input.pick");
  const checked = () => [...main.querySelectorAll("input.pick:checked")];
  const rowOf = (id) => main.querySelector('li.sp-row[data-id="' + id + '"]');

  // same formula as capScale in plan.go
  function layout(add, n) {
    const box = main.querySelector("[data-cap-box]");
    if (!box) return;
    const done = Number(box.dataset.done), open = Number(box.dataset.open);
    const cap = box.dataset.cap === "" ? 0 : Number(box.dataset.cap), vel = box.dataset.vel === "" ? 0 : Number(box.dataset.vel);
    const total = done + open + add;
    const scale = Math.max(total, cap, vel) * 1.15;
    const pct = (v) => (scale > 0 ? Math.min(100, (v * 100) / scale) : 0).toFixed(1) + "%";
    box.querySelector("i.done").style.width = pct(done);
    box.querySelector("i.rest").style.width = pct(open);
    const hatch = box.querySelector("i.add");
    hatch.hidden = add <= 0;
    hatch.style.width = pct(Math.max(add, 0));
    hatch.title = T("js.plan.selected_hint", add);
    const v = box.querySelector("b.vel"), l = box.querySelector("b.lim");
    if (v) v.style.left = pct(vel);
    if (l) l.style.left = pct(cap);
    const sel = box.querySelector(".cap-sel");
    sel.hidden = add <= 0;
    box.querySelector("[data-cap-add]").textContent = "+" + add;
    const warn = box.querySelector("[data-cap-warn]");
    const parts = [];
    if (cap && total > cap) parts.push(T("js.plan.over_cap", total - cap));
    if (vel && total > vel) parts.push(T("js.plan.over_vel", Math.round((total - vel) * 10) / 10));
    if (add > 0) {
      warn.hidden = false;
      warn.textContent = "";
      warn.append(T("js.plan.with_sel", n));
      const b = document.createElement("b");
      b.textContent = total + (cap ? " / " + cap : "") + " SP";
      warn.append(b, parts.length ? ", " + parts.join(T("js.plan.and")) + "." : ".");
      warn.style.color = parts.length ? "" : "var(--muted)";
    } else if (parts.length && cap && done + open > cap) {
      warn.hidden = false;
      warn.textContent = T("js.plan.over_line", total, cap, total - cap);
      warn.style.color = "";
    } else warn.hidden = true;
  }

  let lastBox = null, dryToken = 0, dryTimer = 0;
  function spOf(list) { return list.reduce((s, c) => s + Number(c.closest("li").dataset.sp || 0), 0); }
  function sync() {
    const sel = checked();
    const bar = main.querySelector("[data-plan-bar]");
    if (!bar) return;
    bar.hidden = sel.length === 0;
    const side = sel.length ? sideOf(sel[0].closest("li")) : "";
    for (const b of bar.querySelectorAll("[data-side]")) b.hidden = b.dataset.side !== side;
    bar.querySelector("[data-plan-count]").textContent = T("js.app.selected", sel.length) + " · " + spOf(sel) + " SP";
    for (const r of main.querySelectorAll("li.sp-row")) r.classList.toggle("sel", !!boxOf(r) && boxOf(r).checked);
    // the dry run gives the exact number
    clearTimeout(dryTimer);
    const ids = side === "backlog" ? sel.map((c) => Number(c.value)) : [];
    if (!ids.length) { dryToken++; layout(0, 0); return; }
    layout(spOf(sel), sel.length);
    dryTimer = setTimeout(() => dryRun(ids), 150);
  }
  async function dryRun(ids) {
    const t = ++dryToken;
    let res;
    try {
      res = await TB.api("POST", "/api/v1/sprints/" + sprintID() + "/plan", { add: ids, dry_run: true, ack_warnings: true });
    } catch (e) {
      if (t !== dryToken) return;
      // the server would refuse: show the reason before the click
      const warn = main.querySelector("[data-cap-warn]");
      if (warn) { warn.hidden = false; warn.style.color = ""; warn.textContent = T("js.plan.cannot_add", failText(e)); }
      return;
    }
    if (t !== dryToken) return;
    layout(res.after.points - res.sprint.points, ids.length);
  }
  function failText(e) {
    const f = e.data && e.data.failures;
    if (!f || !f.length) return e.message;
    return f.map((x) => { const r = rowOf(x.id); return (r ? r.dataset.handle : "#" + x.id) + ": " + x.error; }).join("; ");
  }
  function clearSel() { checked().forEach((c) => { c.checked = false; }); lastBox = null; sync(); }

  main.addEventListener("click", (e) => {
    const btn = e.target.closest("[data-strip-toggle]");
    if (!btn) return;
    const on = btn.getAttribute("aria-pressed") !== "true";
    btn.setAttribute("aria-pressed", String(on));
    document.cookie = "tb_plan_strip=" + (on ? "1" : "0") + "; path=/sprints/plan; max-age=31536000; samesite=lax";
    TB.refresh();
  });

  main.addEventListener("click", (e) => {
    const c = e.target.closest("input.pick");
    if (!c) return;
    if (e.shiftKey && lastBox && lastBox !== c && lastBox.isConnected && lastBox.closest("[data-plan-list]") === c.closest("[data-plan-list]")) {
      const all = [...c.closest("[data-plan-list]").querySelectorAll("input.pick:not(:disabled)")].filter((x) => !x.closest(".grp.collapsed"));
      const a = all.indexOf(lastBox), b = all.indexOf(c);
      for (const x of all.slice(Math.min(a, b), Math.max(a, b) + 1)) x.checked = c.checked;
    }
    lastBox = c;
    // adding and removing cannot be one action
    if (c.checked) for (const o of checked()) if (sideOf(o.closest("li")) !== sideOf(c.closest("li"))) o.checked = false;
    sync();
  });

  // after a redraw focus returns to the neighbour
  function neighbour(ids) {
    for (const id of ids) {
      const r = rowOf(id);
      let n = r && r.nextElementSibling;
      while (n && ids.includes(Number(n.dataset.id))) n = n.nextElementSibling;
      if (!n && r) { n = r.previousElementSibling; while (n && ids.includes(Number(n.dataset.id))) n = n.previousElementSibling; }
      if (n && n.dataset.id) return Number(n.dataset.id);
    }
    return null;
  }
  function refocus(id, side) {
    const r = id && rowOf(id);
    const t = r && (r.querySelector("button.add, button.rm:not(:disabled)") || boxOf(r));
    if (t) { t.focus({ preventScroll: false }); return; }
    const first = main.querySelector('[data-plan-list="' + side + '"] button:not(:disabled), [data-plan-list="' + side + '"] input:not(:disabled)');
    if (first) first.focus();
  }

  async function perform(ids, to, side) {
    if (!ids.length) return;
    const items = ids.map((id) => window.TBMove.item(rowOf(id)));
    const near = neighbour(ids);
    const rec = await window.TBMove.move(items, to);
    if (!rec) return;
    lastBox = null;
    refocus(near, side);
  }
  const addIDs = (ids, target) => perform(ids, String(target || sprintID()), "backlog");
  const removeIDs = (ids) => perform(ids, "from:" + sprintID(), "sprint");
  // an epic ticked or taken by button stands for its issues, as TBMove.move counts
  const ticked = () => checked().map((c) => Number(c.value));

  main.addEventListener("click", (e) => {
    const add = e.target.closest("button[data-plan-add]");
    if (add) { e.preventDefault(); addIDs([Number(add.dataset.planAdd)]); return; }
    const rm = e.target.closest("button[data-plan-remove]");
    if (rm) { e.preventDefault(); if (!rm.disabled) removeIDs([Number(rm.dataset.planRemove)]); return; }
    if (e.target.closest("button[data-plan-bulk-add]")) { e.preventDefault(); addIDs(ticked()); return; }
    if (e.target.closest("button[data-plan-bulk-remove]")) { e.preventDefault(); removeIDs(ticked()); return; }
    if (e.target.closest("button[data-plan-clear]")) { e.preventDefault(); clearSel(); return; }
  });

  TB.onPlanPick = (btn, target) => {
    const ids = btn.dataset.planOf ? [Number(btn.dataset.planOf)] : ticked();
    addIDs(ids, target);
  };

  const textual = (el) => el && (el.isContentEditable || el.tagName === "TEXTAREA" || el.tagName === "SELECT" ||
    (el.tagName === "INPUT" && !/^(checkbox|radio|button|submit)$/.test(el.type)));
  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || textual(e.target) || document.querySelector(".combo")) return;
    const cur = main.querySelector("li.sp-row.kb-cur");
    if (e.code === "Escape") { if (checked().length) clearSel(); return; }
    if (e.code === "KeyX" && cur && boxOf(cur) && !boxOf(cur).disabled) {
      e.preventDefault();
      // click goes through the same handler as the mouse (Shift selects a range)
      boxOf(cur).dispatchEvent(new MouseEvent("click", { bubbles: true, shiftKey: e.shiftKey }));
      return;
    }
    const sel = checked();
    const targets = sel.length ? sel.map((c) => c.closest("li")) : cur ? [cur] : [];
    if (!targets.length) return;
    const side = sideOf(targets[0]);
    const ids = targets.map((r) => Number(r.dataset.id));
    if (e.code === "KeyA" && side === "backlog" && sprintID()) {
      e.preventDefault();
      if (e.shiftKey) {
        const b = sel.length ? main.querySelector("[data-sprint-pick=plan-bulk]") : cur.querySelector("[data-sprint-pick=plan]");
        if (b) b.click();
      } else addIDs(ids);
    } else if (e.code === "Delete" && side === "sprint") {
      const ok = targets.filter((r) => { const b = r.querySelector("button[data-plan-remove]"); return b && !b.disabled; });
      if (ok.length) { e.preventDefault(); removeIDs(ok.map((r) => Number(r.dataset.id))); }
    }
  });

  window.TBPlan = { addIDs, removeIDs, layout, sync, rowOf, rows, checked };
})();
