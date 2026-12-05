// Экран планирования спринта (DOSKA-43, /sprints/plan). Свой код поверх app.js:
// тот же api(), тот же refresh() и тот же тост; своего состояния страница не
// держит — каждое действие идёт через POST /api/sprints/{id}/plan (всё или
// ничего), затем #main перечитывается с сервера. Выбор — галки input.pick:
// пока хоть одна стоит, автообновление не идёт (app.js typing()).
(function () {
  "use strict";
  const T = window.t; // сообщения каталога (i18n.js)
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-plan]")) return;
  const root = () => main.querySelector("[data-plan]");
  const sprintID = () => root().dataset.sprintId;
  const sprintName = () => root().dataset.sprintName;
  const rows = (side) => [...main.querySelectorAll('[data-plan-list="' + side + '"] > li.sp-row')];
  const sideOf = (row) => row.closest("[data-plan-side]").dataset.planSide;
  const boxOf = (row) => row.querySelector("input.pick");
  const checked = () => [...main.querySelectorAll("input.pick:checked")];
  const rowOf = (id) => main.querySelector('li.sp-row[data-id="' + id + '"]');

  // ---------- полоса ёмкости ----------
  // Те же числа и формула шкалы, что на сервере (plan.go capScale): запас 15%.
  // add — SP выбранного слева, штриховка и строка «With the N selected…».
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

  // ---------- выбор ----------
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
    // Штриховка «+N»: объём выбранного слева; точное число даёт пробный прогон.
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
      res = await TB.api("POST", "/api/sprints/" + sprintID() + "/plan", { add: ids, dry_run: true, ack_warnings: true, author: TB.owner });
    } catch (e) {
      if (t !== dryToken) return;
      // Сервер отказал бы: покажем причину сразу, до щелчка.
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
    const c = e.target.closest("input.pick");
    if (!c) return;
    // Shift+щелчок — диапазон от прошлой отметки в том же списке.
    if (e.shiftKey && lastBox && lastBox !== c && lastBox.isConnected && lastBox.closest("ol") === c.closest("ol")) {
      const all = [...c.closest("ol").querySelectorAll("input.pick:not(:disabled)")];
      const a = all.indexOf(lastBox), b = all.indexOf(c);
      for (const x of all.slice(Math.min(a, b), Math.max(a, b) + 1)) x.checked = c.checked;
    }
    lastBox = c;
    // Выбор живёт на одной стороне: добавить и вынуть одним действием нельзя.
    if (c.checked) for (const o of checked()) if (sideOf(o.closest("li")) !== sideOf(c.closest("li"))) o.checked = false;
    sync();
  });

  // ---------- действия ----------
  function planBody(extra) { return Object.assign({ author: TB.owner }, extra); }
  function planFail(e) {
    const f = e.data && e.data.failures;
    if (f && f.length) e.message = T("js.app.nothing_changed") + failText(e);
    throw e;
  }
  // Соседняя строка: после перерисовки фокус возвращается на неё (как busy() для кнопки).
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

  // add — задачи в спринт target (по умолчанию выбранный справа); remove — из него в бэклог.
  async function perform(kind, ids, target) {
    if (!ids.length) return;
    const sid = target || sprintID();
    const side = kind === "add" ? "backlog" : "sprint";
    const prev = ids.map((id) => { const r = rowOf(id); return r ? { id, handle: r.dataset.handle, label: r.dataset.statusLabel, status: r.dataset.status, updated: r.dataset.updated } : { id, handle: "#" + id, label: "", status: "", updated: "" }; });
    const near = neighbour(ids);
    // if_updated_at — версия строки, которую видел владелец: тронутую с тех пор задачу сервер отклонит (409).
    const seen = {};
    prev.forEach((it) => { if (it.updated) seen[it.id] = it.updated; });
    const body = planBody(Object.assign(kind === "add" ? { add: ids } : { remove: ids }, Object.keys(seen).length ? { if_updated_at: seen } : {}));
    const res = await TB.run(TB.ack((x) => TB.api("POST", "/api/sprints/" + sid + "/plan", { ...body, ...x })).catch(planFail));
    if (!res) return;
    lastBox = null;
    const name = res.sprint.name;
    const one = res.tasks.length === 1 ? res.tasks[0] : null;
    let msg;
    if (one) {
      const st = prev[0].label && prev[0].label !== one.status_label ? " (" + prev[0].label + " → " + one.status_label + ")" : "";
      msg = kind === "add" ? T("js.app.joined_sprint", prev[0].handle, name) + st : T("js.plan.left", prev[0].handle, name) + st;
    } else msg = kind === "add" ? T("js.plan.n_added", res.tasks.length, name) : T("js.plan.n_back", res.tasks.length);
    const rec = { res, prev, kind, sid };
    TB.sayUndo(msg, () => undo(rec));
    refocus(near, side);
    return rec;
  }
  // Отмена последнего действия (DOSKA-52) — одним вызовом того же эндпоинта плана:
  // обратное add/remove всей группы, всё или ничего, с if_updated_at из ответа действия
  // (тронули за это время — 409, и ничего не изменено). «undo» разрешает начатой задаче,
  // которую только что добавили, выйти из спринта без смены статуса. Статус, который
  // правило «спринт ⇔ статус» вернуло не тот, ставится вторым шагом — по возможности:
  // отказ процесса здесь не ошибка. После любого исхода страница перечитывается.
  function undo(rec) {
    const stamps = {};
    rec.res.tasks.forEach((t) => { stamps[t.id] = t.updated_at; });
    const ids = rec.prev.map((it) => it.id);
    const body = planBody(Object.assign({ if_updated_at: stamps, undo: true }, rec.kind === "add" ? { remove: ids } : { add: ids }));
    const restore = async (res) => {
      for (const it of rec.prev) {
        const t = res.tasks.find((x) => x.id === it.id);
        if (!it.status || !t || t.status === it.status) continue;
        try { await TB.api("PATCH", "/api/tasks/" + it.id, { status: it.status, if_updated_at: t.updated_at, author: TB.owner }); } catch (e) { /* процесс не пускает обратно — остаётся статус правила */ }
      }
      return res;
    };
    TB.run(TB.api("POST", "/api/sprints/" + rec.sid + "/plan", body).catch(planFail).then(restore)
      .catch((e) => TB.refresh().then(() => { throw e; })), T("js.app.undone"));
  }
  const addIDs = (ids, target) => perform("add", ids, target);
  const removeIDs = (ids) => perform("remove", ids);

  main.addEventListener("click", (e) => {
    const add = e.target.closest("button[data-plan-add]");
    if (add) { e.preventDefault(); addIDs([Number(add.dataset.planAdd)]); return; }
    const rm = e.target.closest("button[data-plan-remove]");
    if (rm) { e.preventDefault(); if (!rm.disabled) removeIDs([Number(rm.dataset.planRemove)]); return; }
    if (e.target.closest("button[data-plan-bulk-add]")) { e.preventDefault(); addIDs(checked().map((c) => Number(c.value))); return; }
    if (e.target.closest("button[data-plan-bulk-remove]")) { e.preventDefault(); removeIDs(checked().map((c) => Number(c.value))); return; }
    if (e.target.closest("button[data-plan-clear]")) { e.preventDefault(); clearSel(); return; }
    if (e.target.closest("button[data-plan-new]")) { dlg.showModal(); const n = dlg.querySelector("input[name=name]"); n.focus(); n.select(); return; }
    if (e.target.closest("button[data-plan-newcancel]")) dlg.close();
  });

  // Форма создания — тот же набор полей, что на /sprints; Esc закрывает диалог без запроса.
  const dlg = document.querySelector("[data-plan-newform]");
  dlg.querySelector("form").addEventListener("submit", (e) => {
    e.preventDefault();
    const d = { author: TB.owner };
    new FormData(e.target).forEach((v, k) => { d[k] = String(v).trim(); });
    d.capacity = d.capacity === "" ? 0 : Number(d.capacity);
    const btn = e.target.querySelector("button.primary");
    btn.disabled = true;
    TB.api("POST", "/api/sprints", d)
      .then((sp) => { location.href = "/sprints/plan?sprint=" + sp.id; })
      .catch((err) => { TB.say(err.message, true); btn.disabled = false; });
  });

  // «Add to sprint…»: выбор спринта по имени (app.js openCombo) отдаёт сюда номер.
  TB.onPlanPick = (btn, target) => {
    const ids = btn.dataset.planOf ? [Number(btn.dataset.planOf)] : checked().map((c) => Number(c.value));
    addIDs(ids, target);
  };

  // ---------- клавиши ----------
  // x — отметить строку под курсором (j/k из keys.js), a — в выбранный спринт,
  // Shift+A — выбор спринта, Delete — из спринта, Esc — снять выбор.
  const textual = (el) => el && (el.isContentEditable || el.tagName === "TEXTAREA" || el.tagName === "SELECT" ||
    (el.tagName === "INPUT" && !/^(checkbox|radio|button|submit)$/.test(el.type)));
  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || textual(e.target) || document.querySelector(".combo")) return;
    const cur = main.querySelector("li.sp-row.kb-cur");
    if (e.code === "Escape") { if (checked().length) clearSel(); return; }
    if (e.code === "KeyX" && cur && boxOf(cur) && !boxOf(cur).disabled) {
      e.preventDefault();
      // click сам переключает галку и проходит тот же обработчик, что щелчок мышью (Shift — диапазон)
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

  // ---------- перетаскивание (DOSKA-51) ----------
  // Ускоритель, а не единственный путь: кнопки и клавиши делают то же. Строку (или
  // группу отмеченных) тянут из бэклога в спринт и обратно; внутри бэклога — меняют ранг.
  let drag = null;
  const panel = (side) => main.querySelector('[data-plan-side="' + side + '"]');
  function dragEnd() {
    drag = null;
    main.querySelectorAll(".dragging, .over-drop, .drop-before, .drop-after").forEach((x) => x.classList.remove("dragging", "over-drop", "drop-before", "drop-after"));
    const z = main.querySelector("[data-plan-drop]");
    if (z) { z.hidden = true; z.classList.remove("over"); }
  }
  main.addEventListener("dragstart", (e) => {
    const row = e.target.closest && e.target.closest("li.sp-row[draggable=true]");
    if (!row || !main.querySelector("[data-plan]")) return;
    const sel = checked().filter((c) => sideOf(c.closest("li")) === sideOf(row));
    const group = boxOf(row) && boxOf(row).checked ? sel.map((c) => c.closest("li")) : [row];
    drag = { side: sideOf(row), rows: group, ids: group.map((r) => Number(r.dataset.id)) };
    group.forEach((r) => r.classList.add("dragging"));
    const z = main.querySelector("[data-plan-drop]");
    if (z && drag.side === "backlog") z.hidden = false;
  });
  main.addEventListener("dragend", dragEnd);
  const target = (e) => {
    if (!drag) return null;
    const row = e.target.closest("[data-plan-list=backlog] > li.sp-row");
    if (drag.side === "backlog") {
      if (e.target.closest("[data-plan-side=sprint]") && sprintID()) return { kind: "add" };
      if (row && !drag.ids.includes(Number(row.dataset.id))) return { kind: "rank", row };
      return null;
    }
    return e.target.closest("[data-plan-side=backlog]") ? { kind: "remove" } : null;
  };
  main.addEventListener("dragover", (e) => {
    const t = target(e);
    main.querySelectorAll(".over-drop, .drop-before, .drop-after").forEach((x) => x.classList.remove("over-drop", "drop-before", "drop-after"));
    const z = main.querySelector("[data-plan-drop]");
    if (z) z.classList.toggle("over", !!t && t.kind === "add");
    if (!t) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (t.kind === "rank") {
      const after = e.clientY > t.row.getBoundingClientRect().top + t.row.offsetHeight / 2;
      t.row.classList.add(after ? "drop-after" : "drop-before");
    } else panel(t.kind === "add" ? "sprint" : "backlog").classList.add("over-drop");
  });
  main.addEventListener("drop", (e) => {
    const t = target(e);
    if (!t) return;
    e.preventDefault();
    const d = drag;
    const after = t.row && e.clientY > t.row.getBoundingClientRect().top + t.row.offsetHeight / 2;
    dragEnd();
    if (t.kind === "add") addIDs(d.ids);
    else if (t.kind === "remove") removeIDs(d.ids);
    else rankMove(d.ids, Number(t.row.dataset.id), after);
  });
  // rankMove — ранг внутри бэклога: /move, как в бэклоге проекта. Группа встаёт подряд, в прежнем порядке.
  function rankMove(ids, anchor, after) {
    let chain = Promise.resolve();
    let prev = anchor, first = true;
    for (const id of ids) {
      const body = { author: TB.owner };
      body[first ? (after ? "after" : "before") : "after"] = prev;
      chain = chain.then(() => TB.api("POST", "/api/tasks/" + id + "/move", body));
      prev = id; first = false;
    }
    TB.run(chain, ids.length === 1 ? T("js.plan.reranked") : T("js.plan.n_reranked", ids.length));
  }

  window.TBPlan = { addIDs, removeIDs, perform, layout, sync, rowOf, rows, checked };
})();
