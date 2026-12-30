// Разметка сервера — источник правды: выбор клиента лежит в localStorage и накладывается после каждой подмены #main.
(function () {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-board]")) return;
  const LS = {
    get(k, d) { try { const v = localStorage.getItem("tb.board." + k); return v === null ? d : v; } catch (_) { return d; } },
    set(k, v) { try { localStorage.setItem("tb.board." + k, v); } catch (_) { /* приватный режим */ } },
  };
  const list = (k) => { try { const v = JSON.parse(LS.get(k, "[]")); return Array.isArray(v) ? v : []; } catch (_) { return []; } };
  const wrap = () => main.querySelector("[data-board]");
  const board = () => main.querySelector(".board");
  const params = () => new URLSearchParams(location.search);

  // выбор из localStorage старой версии один раз переезжает в куку
  const setCookie = (name, v) => { document.cookie = "tb_" + name + "=" + encodeURIComponent(v) + "; path=/; max-age=31536000; SameSite=Lax"; };
  const hasCookie = (name) => document.cookie.split("; ").some((c) => c.startsWith("tb_" + name + "="));
  for (const k of ["lanes", "size"]) if (!hasCookie(k)) { const v = LS.get(k, ""); if (v) setCookie(k, v); }
  main.addEventListener("click", (e) => {
    const a = e.target.closest("a[data-lanes]");
    if (a) { LS.set("lanes", a.dataset.lanes); setCookie("lanes", a.dataset.lanes); }
  });

  function setSize(size, remember) {
    const b = board();
    if (!b) return;
    if (!/^[sml]$/.test(size)) size = "m"; // из адреса или localStorage — непроверенное
    b.classList.remove("s", "m", "l");
    b.classList.add(size);
    b.dataset.size = size;
    for (const x of main.querySelectorAll("button[data-size]")) {
      const on = x.dataset.size === size;
      x.classList.toggle("on", on);
      x.setAttribute("aria-pressed", on ? "true" : "false");
    }
    const form = main.querySelector("#board-filters");
    let h = form && form.querySelector("input[name=size]");
    if (form && !h) { h = document.createElement("input"); h.type = "hidden"; h.name = "size"; form.append(h); }
    if (h) h.value = size;
    if (remember) {
      LS.set("size", size);
      setCookie("size", size);
      const p = params();
      p.set("size", size);
      history.replaceState(null, "", location.pathname + "?" + p.toString());
    }
  }
  // an empty column is a strip until it is opened by hand or a card is dragged over it
  const opened = new Set();
  let peek = "";
  function applyCols() {
    const b = board();
    if (!b) return;
    const off = new Set(list("cols"));
    const panelKey = "panel:backlog";
    for (const h of b.querySelectorAll(".colh[data-empty]")) if (!opened.has(h.dataset.col)) off.add(h.dataset.col);
    if (peek && peek !== panelKey && b.querySelector('.colh[data-empty][data-col="' + CSS.escape(peek) + '"]')) off.delete(peek);
    const heads = [...b.querySelectorAll(".colh")];
    const panel = main.querySelector("[data-backlog-panel]");
    const ph = panel && panel.querySelector(".colh");
    if (panel) panel.classList.toggle("collapsed", off.has("panel:backlog"));
    for (const h of ph ? [...heads, ph] : heads) {
      const c = off.has(h.dataset.col);
      h.classList.toggle("collapsed", c);
      const t = h.querySelector(".cc");
      if (t) t.setAttribute("aria-expanded", c ? "false" : "true");
      const v = h.querySelector(".vt");
      if (v) v.setAttribute("aria-expanded", c ? "false" : "true");
    }
    for (const c of b.querySelectorAll(".col")) c.classList.toggle("collapsed", off.has(c.dataset.col));
    // one or two open columns do not take the whole width
    const wide = heads.filter((h) => !off.has(h.dataset.col)).length > 2 ? "1fr" : "480px";
    b.style.setProperty("--tpl", heads.map((h) => (off.has(h.dataset.col) ? "34px" : "minmax(112px, " + wide + ")")).join(" "));
    b.style.setProperty("--tpl-s", heads.map((h) => (off.has(h.dataset.col) ? "34px" : "86vw")).join(" "));
  }
  // «Uncategorized» эпиков и «Unassigned» — разные; cols общий для всех проектов и не чистится намеренно
  const laneKey = (k) => ((board() || {}).dataset || {}).lanes + ":" + k;
  function applyLanes() {
    const off = new Set(list("lanes-off"));
    for (const l of main.querySelectorAll(".yt-lane")) {
      const c = off.has(laneKey(l.dataset.lane));
      l.classList.toggle("collapsed", c);
      const t = l.querySelector("[data-lane-toggle]");
      if (t) t.setAttribute("aria-expanded", c ? "false" : "true");
    }
    for (const c of main.querySelectorAll(".col[data-lane]")) c.classList.toggle("lane-off", c.dataset.lane !== "" && off.has(laneKey(c.dataset.lane)));
  }
  function apply() {
    const p = params();
    setSize(p.get("size") || LS.get("size", "m"), false);
    applyCols();
    applyLanes();
    syncBar();
  }
  TB.hooks.push({
    save() { const a = main.querySelector("[data-backlog-panel]"); return { aside: a ? a.scrollTop : 0, qf: qfFocused() }; },
    restore(k) {
      apply();
      if (k && k.qf) qfFocus(k.qf);
      const a = main.querySelector("[data-backlog-panel]");
      if (a && k && k.aside) a.scrollTop = k.aside;
    },
  });

  function toggleIn(key, v) {
    const s = new Set(list(key));
    if (s.has(v)) s.delete(v); else s.add(v);
    LS.set(key, JSON.stringify([...s]));
  }
  function toggleCol(btn) {
    const key = btn.dataset.collapse, h = btn.closest(".colh"), open = btn.classList.contains("vt");
    if (h.hasAttribute("data-empty")) {
      // collapsing an emptied column is the strip again, not a choice to remember
      if (open) opened.add(key); else opened.delete(key);
      if (list("cols").includes(key)) toggleIn("cols", key);
    } else {
      toggleIn("cols", key);
    }
    applyCols();
  }
  const emptyCol = (key) => !!board().querySelector('.colh[data-empty][data-col="' + CSS.escape(key) + '"]');
  main.addEventListener("dragover", (e) => {
    const t = board() && e.target.closest(".board [data-col]");
    if (!t || !(drag || main.querySelector(".card.dragging"))) return;
    const key = emptyCol(t.dataset.col) ? t.dataset.col : "";
    if (key === peek) return;
    peek = key;
    applyCols();
  });
  main.addEventListener("dragend", (e) => {
    if (!peek) return;
    peek = "";
    // after a drop the refresh redraws the column; a strip closing before it would only flicker
    if (e.dataTransfer.dropEffect === "none") applyCols();
  });

  main.addEventListener("click", (e) => {
    const sz = e.target.closest("button[data-size]");
    if (sz) { setSize(sz.dataset.size, true); return; }
    const col = e.target.closest("button[data-collapse]");
    if (col) {
      toggleCol(col);
      // кнопка скрылась — фокус на парную, иначе упадёт на body
      const h = col.closest(".colh");
      const next = h && h.querySelector(col.classList.contains("cc") ? ".vt" : ".cc");
      if (next) next.focus();
      return;
    }
    const ln = e.target.closest("button[data-lane-toggle]");
    if (ln) { toggleIn("lanes-off", laneKey(ln.dataset.laneToggle)); applyLanes(); return; }
    const bl = e.target.closest("button[data-backlog-add]");
    if (bl) { backlogAdd(bl.dataset.backlogAdd, null, bl); return; }
  });

  const picked = () => [...main.querySelectorAll(".board input.pick:checked")];
  function syncBar() {
    const bar = main.querySelector("[data-board-bar]");
    if (!bar) return;
    const sel = picked();
    bar.hidden = sel.length === 0;
    let sp = 0;
    for (const c of sel) {
      const m = /(\d+)\s*SP/.exec((c.closest(".card").querySelector(".bot .sp") || {}).textContent || "");
      if (m) sp += Number(m[1]);
    }
    bar.querySelector("[data-board-count]").textContent = T("js.app.selected", sel.length) + (sp ? " · " + sp + " SP" : "");
  }
  main.addEventListener("change", (e) => { if (e.target.matches(".board input.pick")) syncBar(); });
  function bulkFail(e) {
    const f = e.data && e.data.failures;
    if (f && f.length) {
      const names = (id) => { const c = main.querySelector('.card[data-id="' + id + '"]'); return c ? c.dataset.handle : "#" + id; };
      e.message = T("js.app.nothing_changed") + f.map((x) => names(x.id) + ": " + x.error).join("; ");
    }
    throw e;
  }
  function assignToMe(el) {
    const ids = picked().map((c) => Number(c.value));
    if (!ids.length) return;
    TB.run(TB.api("POST", "/api/v1/issues/bulk", { ids, assignee: TB.me }).catch(bulkFail), T("js.app.assigned", ids.length));
  }
  main.addEventListener("click", (e) => {
    if (e.target.closest("[data-board-assign]")) { assignToMe(); return; }
    if (e.target.closest("[data-board-clear]")) { clearSel(); return; }
    const sp = e.target.closest("[data-board-sprint]");
    if (sp) {
      const ids = picked().map((c) => Number(c.value));
      if (!ids.length) return;
      TB.run(TB.ack((x) => TB.api("POST", "/api/v1/issues/bulk", { ids, sprint: sp.dataset.name, ...x })).catch(bulkFail), T("js.board.moved", sp.dataset.name, ids.length));
    }
  });
  function clearSel() { picked().forEach((c) => { c.checked = false; }); syncBar(); }

  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  document.addEventListener("keydown", (e) => {
    if (!wrap()) return;
    if (e.ctrlKey && !e.shiftKey && !e.altKey && e.code === "KeyM" && picked().length) { e.preventDefault(); assignToMe(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape" && !e.defaultPrevented && picked().length && !document.querySelector("#keys-help")) { clearSel(); return; }
    if (typing(e.target) || e.defaultPrevented) return;
    if (e.code === "KeyX") {
      const cur = main.querySelector(".card.kb-cur input.pick");
      if (cur) { e.preventDefault(); cur.checked = !cur.checked; syncBar(); }
    }
  });

  // Backlog → To Do одним шагом (правило сервера), в другую колонку — дальше обычным переходом
  let drag = null;
  const sprintID = () => (wrap() || {}).dataset ? wrap().dataset.sprintId : "";
  main.addEventListener("dragstart", (e) => {
    const row = e.target.closest(".yt-bl-row");
    if (!row) return;
    drag = row;
    for (const c of main.querySelectorAll(".col[data-drop-status]:not(.collapsed:not([data-empty]))")) c.classList.add("can-drop");
  });
  main.addEventListener("dragend", () => {
    drag = null;
    for (const c of main.querySelectorAll(".can-drop, .drop-col")) c.classList.remove("can-drop", "drop-col");
  });
  main.addEventListener("dragover", (e) => {
    if (!drag) return;
    const col = e.target.closest(".col[data-drop-status]");
    if (!col || col.classList.contains("collapsed")) return;
    e.preventDefault();
    for (const x of main.querySelectorAll(".drop-col")) if (x !== col) x.classList.remove("drop-col");
    col.classList.add("drop-col");
  });
  main.addEventListener("drop", (e) => {
    if (!drag) return;
    const col = e.target.closest(".col[data-drop-status]");
    if (!col) return;
    e.preventDefault();
    const id = drag.dataset.id;
    drag = null;
    backlogAdd(id, col.dataset.dropStatus, null);
  });
  async function backlogAdd(id, status, el) {
    const sid = sprintID();
    const row = main.querySelector('.yt-bl-row[data-id="' + id + '"]');
    const handle = row ? row.dataset.handle : "#" + id;
    if (!sid) { TB.say(T("js.board.pick_sprint"), true); return; }
    const name = wrap().dataset.sprintName;
    try {
      await TB.api("POST", "/api/v1/sprints/" + sid + "/plan", { add: [Number(id)] }).catch((e) => {
        const f = e.data && e.data.failures;
        if (f && f.length) e.message = handle + ": " + f.map((x) => x.error).join("; ");
        throw e;
      });
    } catch (e) {
      TB.say(e.message, true);
      return;
    }
    if (status) {
      const t = await TB.api("GET", "/api/v1/issues/" + id);
      if (t.status !== status) {
        try {
          await TB.api("PATCH", "/api/v1/issues/" + id, { status });
        } catch (e) {
          await TB.refresh();
          TB.say(T("js.board.cannot_col", handle, name, t.status_label, e.message), true);
          return;
        }
      }
    }
    await TB.refresh();
    TB.say(T("js.board.added", handle, name));
  }

  // Быстрые фильтры: включённые — в адресе.
  const qfBox = () => main.querySelector("[data-qf]");
  const qfOn = () => [...main.querySelectorAll("[data-qf-id][aria-pressed=true]")].map((b) => b.dataset.qfId);
  function qfURL(ids) {
    const p = params();
    if (ids.length) p.set("qf", ids.join(",")); else p.delete("qf");
    const s = p.toString();
    return location.pathname + (s ? "?" + s : "");
  }
  // подмена разметки роняет фокус с кнопки ряда
  function qfFocused() {
    const a = document.activeElement;
    if (!a || !a.closest("[data-qf]")) return "";
    if (a.dataset.qfId) return '[data-qf-id="' + CSS.escape(a.dataset.qfId) + '"]';
    return ["[data-qf-reset]", ".qf-cfg"].find((sel) => a.matches(sel)) || "[data-qf-toggle]";
  }
  function qfFocus(sel) {
    const box = qfBox();
    if (!box) return;
    const b = box.querySelector(sel);
    // hidden in the closed popup — the focus goes to "Filters"
    (b && b.checkVisibility() ? b : box.querySelector("[data-qf-toggle]")).focus({ preventScroll: true });
  }
  const live = document.createElement("div");
  live.className = "vh";
  live.setAttribute("role", "status");
  document.body.append(live);
  let queue = Promise.resolve();
  function qfGo(ids, focusID) {
    history.pushState(null, "", qfURL(ids));
    for (const b of main.querySelectorAll("[data-qf-id]")) {
      const on = ids.includes(b.dataset.qfId);
      b.classList.toggle("on", on);
      b.setAttribute("aria-pressed", on ? "true" : "false");
    }
    queue = queue.then(async () => {
      await TB.refresh();
      const box = qfBox();
      if (!box) return;
      const a = document.activeElement;
      if (a === document.body || box.contains(a)) qfFocus(focusID ? '[data-qf-id="' + CSS.escape(focusID) + '"]' : "[data-qf-toggle]");
      live.textContent = box.dataset.qfSay;
    });
  }
  window.addEventListener("popstate", () => TB.refresh());
  main.addEventListener("click", (e) => {
    const item = e.target.closest("[data-qf-id]");
    if (item) {
      const id = item.dataset.qfId;
      // разметка может отставать от щелчков: набор — из адреса
      const cur = (params().get("qf") || "").split(",").filter(Boolean);
      qfGo(cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id], id);
      return;
    }
    if (e.target.closest("[data-qf-reset]")) qfGo([], "");
  });

  apply();
  // номера, которых доска не приняла, из адреса уходят; только при загрузке — позднее адрес новее разметки
  if (qfBox() && (params().get("qf") || "") !== qfOn().join(",")) history.replaceState(null, "", qfURL(qfOn()));
})();
