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
  TB.hooks.push({ save() {}, restore() { apply(); } });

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
    const add = e.target.closest("button[data-add-card]");
    if (add) { addCard(add); return; }
  });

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
      TB.run(TB.ack((x) => TB.api("POST", "/api/tasks/bulk", { ids, sprint: sp.dataset.name, author: TB.owner, ...x })).catch(bulkFail), T("js.board.moved", sp.dataset.name, ids.length));
    }
  });
  function clearSel() { picked().forEach((c) => { c.checked = false; }); syncBar(); }

  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  document.addEventListener("keydown", (e) => {
    if (!wrap()) return;
    if (e.ctrlKey && !e.shiftKey && !e.altKey && e.code === "KeyM" && picked().length) { e.preventDefault(); assignToMe(); return; }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape" && picked().length && !document.querySelector("#keys-help")) { clearSel(); return; }
    if (typing(e.target) || e.defaultPrevented) return;
    if (e.code === "KeyX") {
      const cur = main.querySelector(".card.kb-cur input.pick");
      if (cur) { e.preventDefault(); cur.checked = !cur.checked; syncBar(); }
    }
  });

  apply();
})();
