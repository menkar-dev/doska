// Экран доски (DOSKA-62…65): дорожки, размер карточек, свёрнутые колонки,
// панель бэклога и панель выбора. Свой код поверх app.js: тот же api(), тот же
// refresh() и тот же тост. Серверная разметка — источник правды: всё, что
// держит клиент (размер, свёрнутое, видимость панели), лежит в localStorage и
// заново накладывается после каждой подмены #main (хук refresh).
(function () {
  "use strict";
  const T = window.t; // сообщения каталога (i18n.js)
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
  const phone = () => matchMedia("(max-width: 640px)").matches;
  const params = () => new URLSearchParams(location.search);

  // ---------- дорожки и размер: параметр адреса, иначе кука ----------
  // Сервер читает tb_lanes / tb_size и рисует доску сразу как надо (review r6, S3):
  // клиентского редиректа и мигания None-раскладки больше нет. Выбор, сохранённый
  // старой версией в localStorage, один раз переезжает в куку.
  const setCookie = (name, v) => { document.cookie = "tb_" + name + "=" + encodeURIComponent(v) + "; path=/; max-age=31536000; SameSite=Lax"; };
  const hasCookie = (name) => document.cookie.split("; ").some((c) => c.startsWith("tb_" + name + "="));
  for (const k of ["lanes", "size"]) if (!hasCookie(k)) { const v = LS.get(k, ""); if (v) setCookie(k, v); }
  main.addEventListener("click", (e) => {
    const a = e.target.closest("a[data-lanes]");
    if (a) { LS.set("lanes", a.dataset.lanes); setCookie("lanes", a.dataset.lanes); }
  });

  // ---------- наложение выбора клиента на свежую разметку ----------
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
  function applyCols() {
    const b = board();
    if (!b) return;
    const off = new Set(list("cols"));
    const heads = [...b.querySelectorAll(".colh")];
    for (const h of heads) {
      const c = off.has(h.dataset.col);
      h.classList.toggle("collapsed", c);
      const t = h.querySelector(".cc");
      if (t) t.setAttribute("aria-expanded", c ? "false" : "true");
      const v = h.querySelector(".vt");
      if (v) v.setAttribute("aria-expanded", c ? "false" : "true");
    }
    for (const c of b.querySelectorAll(".col")) c.classList.toggle("collapsed", off.has(c.dataset.col));
    b.style.setProperty("--tpl", heads.map((h) => (off.has(h.dataset.col) ? "34px" : "minmax(112px, 1fr)")).join(" "));
    b.style.setProperty("--tpl-s", heads.map((h) => (off.has(h.dataset.col) ? "34px" : "86vw")).join(" "));
  }
  // Ключ свёрнутой дорожки — «режим:ключ»: «Uncategorized» эпиков и «Unassigned» — разные.
  // cols хранится по ключу статуса для всех проектов сразу и не чистится — это нарочно.
  // Секция бэклога живёт в том же списке под ключом «panel:backlog» — без префикса режима.
  const laneKey = (k) => (k.startsWith("panel:") ? k : ((board() || {}).dataset || {}).lanes + ":" + k);
  function applyLanes() {
    const off = new Set(list("lanes-off"));
    for (const l of main.querySelectorAll(".yt-lane")) {
      const c = off.has(laneKey(l.dataset.lane));
      l.classList.toggle("collapsed", c);
      const t = l.querySelector("[data-lane-toggle]");
      if (t) t.setAttribute("aria-expanded", c ? "false" : "true");
    }
    const bl = main.querySelector("[data-backlog-panel]");
    if (bl) {
      const c = off.has("panel:backlog");
      bl.classList.toggle("collapsed", c);
      bl.querySelector("[data-lane-toggle]").setAttribute("aria-expanded", c ? "false" : "true");
    }
    for (const c of main.querySelectorAll(".col[data-lane]")) c.classList.toggle("lane-off", c.dataset.lane !== "" && off.has(laneKey(c.dataset.lane)));
  }
  function applyBacklog() {
    const w = wrap();
    if (!w) return;
    const def = phone() ? "0" : "1";
    const on = LS.get("backlog", def) === "1";
    w.classList.toggle("nobacklog", !on);
    const b = main.querySelector("[data-backlog-toggle]");
    if (b) { b.classList.toggle("on", on); b.setAttribute("aria-pressed", on ? "true" : "false"); }
  }
  function apply() {
    const p = params();
    setSize(p.get("size") || LS.get("size", "m"), false);
    applyCols();
    applyLanes();
    applyBacklog();
    syncBar();
  }
  TB.hooks.push({
    save() { const a = main.querySelector("[data-backlog-panel]"); return { aside: a ? a.scrollTop : 0 }; },
    restore(k) {
      apply();
      const a = main.querySelector("[data-backlog-panel]");
      if (a && k && k.aside) a.scrollTop = k.aside;
    },
  });

  // ---------- переключатели ----------
  function toggleIn(key, v) {
    const s = new Set(list(key));
    if (s.has(v)) s.delete(v); else s.add(v);
    LS.set(key, JSON.stringify([...s]));
  }
  main.addEventListener("click", (e) => {
    const sz = e.target.closest("button[data-size]");
    if (sz) { setSize(sz.dataset.size, true); return; }
    const col = e.target.closest("button[data-collapse]");
    if (col) {
      toggleIn("cols", col.dataset.collapse);
      applyCols();
      // Нажатая кнопка скрылась (display: none) — фокус на парную, иначе он падает на body (review r6, S4).
      const h = col.closest(".colh");
      const next = h && h.querySelector(col.classList.contains("cc") ? ".vt" : ".cc");
      if (next) next.focus();
      return;
    }
    const ln = e.target.closest("button[data-lane-toggle]");
    if (ln) { toggleIn("lanes-off", laneKey(ln.dataset.laneToggle)); applyLanes(); return; }
    if (e.target.closest("[data-backlog-toggle]")) { toggleBacklog(); return; }
    const add = e.target.closest("button[data-add-card]");
    if (add) { addCard(add); return; }
    const bl = e.target.closest("button[data-backlog-add]");
    if (bl) { backlogAdd(bl.dataset.backlogAdd, null, bl); return; }
  });
  function toggleBacklog() {
    const w = wrap();
    if (!w) return;
    LS.set("backlog", w.classList.contains("nobacklog") ? "1" : "0");
    applyBacklog();
  }

  // «+ Add card»: форма «+ New issue» раскрывается с родителем-эпиком (или
  // исполнителем дорожки) и проектом эпика.
  function addCard(btn) {
    const d = main.querySelector("details.yt-new");
    if (!d) return;
    d.open = true;
    const f = d.querySelector("form[data-form=create]");
    f.querySelector("[data-card-parent]").value = btn.dataset.parent && btn.dataset.parent !== "0" ? btn.dataset.parent : "";
    f.querySelector("[data-card-assignee]").value = btn.dataset.assignee || "";
    if (btn.dataset.project) f.querySelector("select[name=project]").value = btn.dataset.project;
    f.querySelector("input[name=title]").focus();
  }

  // ---------- выбор карточек и панель действий ----------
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
    TB.run(TB.api("POST", "/api/tasks/bulk", { ids, assignee: TB.owner, author: TB.owner }).catch(bulkFail), T("js.app.assigned", ids.length));
  }
  main.addEventListener("click", (e) => {
    if (e.target.closest("[data-board-assign]")) { assignToMe(); return; }
    if (e.target.closest("[data-board-clear]")) { clearSel(); return; }
    const sp = e.target.closest("[data-board-sprint]");
    if (sp) {
      const ids = picked().map((c) => Number(c.value));
      if (!ids.length) return;
      TB.run(TB.api("POST", "/api/tasks/bulk", { ids, sprint: sp.dataset.name, author: TB.owner }).catch(bulkFail), T("js.board.moved", sp.dataset.name, ids.length));
    }
  });
  function clearSel() { picked().forEach((c) => { c.checked = false; }); syncBar(); }

  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  document.addEventListener("keydown", (e) => {
    if (!wrap()) return;
    if (e.ctrlKey && e.shiftKey && e.code === "Backspace") { e.preventDefault(); toggleBacklog(); return; }
    if (e.ctrlKey && !e.shiftKey && !e.altKey && e.code === "KeyM" && picked().length) { e.preventDefault(); assignToMe(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape" && picked().length && !document.querySelector("#keys-help")) { clearSel(); return; }
    if (typing(e.target) || e.defaultPrevented) return;
    if (e.code === "KeyX") {
      const cur = main.querySelector(".card.kb-cur input.pick");
      if (cur) { e.preventDefault(); cur.checked = !cur.checked; syncBar(); }
    }
  });

  // ---------- панель бэклога: строка → колонка ----------
  // Строка на колонку кладёт задачу в спринт доски (Backlog → To Do одним
  // шагом, правило сервера), а если колонка не To Do — переводит дальше
  // обычным переходом. Отказ сервера показывается как есть.
  let drag = null;
  const sprintID = () => (wrap() || {}).dataset ? wrap().dataset.sprintId : "";
  main.addEventListener("dragstart", (e) => {
    const row = e.target.closest(".yt-bl-row");
    if (!row) return;
    drag = row;
    for (const c of main.querySelectorAll(".col[data-drop-status]:not(.collapsed)")) c.classList.add("can-drop");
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
      await TB.api("POST", "/api/sprints/" + sid + "/plan", { add: [Number(id)], author: TB.owner }).catch((e) => {
        const f = e.data && e.data.failures;
        if (f && f.length) e.message = handle + ": " + f.map((x) => x.error).join("; ");
        throw e;
      });
    } catch (e) {
      TB.say(e.message, true);
      return;
    }
    if (status) {
      const t = await TB.api("GET", "/api/tasks/" + id);
      if (t.status !== status) {
        try {
          await TB.api("PATCH", "/api/tasks/" + id, { status, author: TB.owner });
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

  apply();
})();
