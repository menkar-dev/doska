// Перенос задач в спринт и обратно: /backlog, /sprints, /sprints/plan.
// Строка — li[data-at] ("" — бэклог, "next", номер спринта), цель — [data-drop-to] ("backlog", "next", номер, "from:номер").
(function () {
  "use strict";
  const T = window.t, Tn = window.tn;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB) return;

  const item = (r) => ({ id: Number(r.dataset.id), at: r.dataset.at, atName: r.dataset.atName, type: r.dataset.type,
    via: r.dataset.via, sp: Number(r.dataset.sp || 0), title: r.dataset.title, handle: r.dataset.handle, status: r.dataset.status, label: r.dataset.statusLabel, updated: r.dataset.updated });
  const rowOf = (id) => main.querySelector('[data-at][data-id="' + id + '"]');
  const isSprint = (to) => /^\d+$/.test(to);
  const standsFor = (it, to) => it.type === "epic" && it.at === "" && (isSprint(to) || to === "next");
  const movable = (it, to) => to === "backlog" ? it.at !== "" : to.startsWith("from:") ? it.at === to.slice(5) : it.at !== to;

  // эпик в спринт не входит: вместо него его открытые задачи из бэклога — по серверу, страница может быть обрезана
  async function expand(items, to) {
    const out = [], seen = new Set();
    const put = (it) => { if (!seen.has(it.id)) { seen.add(it.id); out.push(it); } };
    for (const it of items) {
      if (!standsFor(it, to)) { put(it); continue; }
      const list = await TB.apiAll("/api/v1/issues?parent=" + it.id + "&sprint=none&category=backlog,active,waiting");
      for (const t of list) {
        put({ id: t.id, at: t.next_sprint ? "next" : "", type: t.type, handle: t.key || "#" + t.id,
          status: t.status, label: t.status_label, updated: t.updated_at, sp: t.estimate || 0, title: t.title });
      }
    }
    return out;
  }

  // отмеченные строки для пакетной кнопки «в спринт»
  async function expandIDs(ids, to) {
    const items = ids.map((id) => { const r = rowOf(id); return r ? item(r) : { id }; });
    return (await expand(items, to)).filter((it) => it.at === undefined || movable(it, to)).map((it) => it.id);
  }

  const failures = (items) => (e) => {
    const f = e.data && e.data.failures;
    if (f && f.length) {
      e.message = T("js.app.nothing_changed") + f.map((x) => {
        const it = items.find((i) => i.id === x.id);
        return (it && it.handle ? it.handle : "#" + x.id) + ": " + x.error;
      }).join("; ");
    }
    throw e;
  };
  const plan = (sid, body) => (x) => TB.api("POST", "/api/v1/sprints/" + sid + "/plan", { ...body, ...x });
  const bulk = (body) => (x) => TB.api("POST", "/api/v1/issues/bulk", { ...body, ...x });
  const stamps = (list) => {
    const out = {};
    list.forEach((it) => { if (it.updated) out[it.id] = it.updated; });
    return out;
  };

  async function move(items, to) {
    try { items = await expand(items, to); } catch (e) { TB.say(e.message, true); return; }
    items = items.filter((it) => movable(it, to));
    if (!items.length) { TB.say(T("js.app.nothing_to_move")); return; }
    const ids = items.map((it) => it.id);
    const seen = stamps(items);
    const known = Object.keys(seen).length ? { if_updated_at: seen } : {};
    const send = isSprint(to) ? plan(to, { add: ids, ...known })
      : to.startsWith("from:") ? plan(to.slice(5), { remove: ids, ...known })
      : bulk({ ids, sprint: to });
    const res = await TB.run(TB.ack(send).catch(failures(items)));
    if (!res) return;
    const rec = { res, items, to };
    const through = (to === "backlog" || to.startsWith("from:")) && items.find((it) => it.via);
    TB.sayUndo(message(rec) + (through ? ". " + T("js.move.through", through.via) : ""), () => undo(rec));
    link(rec);
    landed(ids);
    return rec;
  }

  function message({ res, items, to }) {
    const one = items.length === 1 && res.tasks.length === 1 ? res.tasks[0] : null;
    // «следующий» — запланированный спринт, если он есть: тогда называем его
    const name = to === "next" ? res.tasks[0] && res.tasks[0].sprint || T("js.app.next_sprint") : res.sprint && res.sprint.name;
    const out = to === "backlog" || to.startsWith("from:");
    if (!one) return out ? Tn("js.move.n_back", items.length) : Tn("js.move.n_added", items.length, name);
    const was = items[0];
    const st = was.label && was.label !== one.status_label ? " (" + was.label + " → " + one.status_label + ")" : "";
    if (!out) return T("js.app.joined_sprint", was.handle, name) + st;
    if (was.at === "next") return T("js.app.unmarked", was.handle);
    return T("js.move.left", was.handle, was.atName || name) + st;
  }

  function link({ res, to }) {
    const t = to === "next" ? res.tasks[0] && res.tasks[0].sprint_id : isSprint(to) && to;
    if (!t) return;
    const a = document.createElement("a");
    a.href = "/sprints/plan?sprint=" + t;
    a.textContent = T("js.move.see");
    document.getElementById("toast").append(" ", a);
  }
  // где встали: строки подсвечены четыре секунды
  function landed(ids) {
    const rows = ids.map(rowOf).filter(Boolean);
    rows.forEach((r) => r.classList.add("just-created"));
    setTimeout(() => rows.forEach((r) => r.classList.remove("just-created")), 4000);
  }

  // Каждая прежняя группа возвращается своим пакетом; начатой вынутой из спринта статус не меняют.
  function undo({ res, items, to }) {
    const fresh = {};
    res.tasks.forEach((t) => { fresh[t.id] = t.updated_at; });
    const groups = new Map();
    for (const it of items) {
      if (!groups.has(it.at)) groups.set(it.at, []);
      groups.get(it.at).push(it);
    }
    const back = async () => {
      let last = [];
      for (const [at, list] of groups) {
        const ids = list.map((it) => it.id);
        const known = {};
        ids.forEach((id) => { known[id] = fresh[id]; });
        let out;
        if (isSprint(at)) out = await TB.api("POST", "/api/v1/sprints/" + at + "/plan", { add: ids, if_updated_at: known });
        else if (isSprint(to)) {
          out = await TB.api("POST", "/api/v1/sprints/" + to + "/plan", { remove: ids, undo: true, if_updated_at: known });
          if (at === "next") out = await TB.api("POST", "/api/v1/issues/bulk", { ids, sprint: "next" });
        } else out = await TB.api("POST", "/api/v1/issues/bulk", { ids, sprint: at === "next" ? "next" : "backlog" });
        last = last.concat(out.tasks);
      }
      // не тот статус по правилу «спринт ⇔ статус» ставится вторым шагом; отказ процесса здесь не ошибка
      for (const it of items) {
        const t = last.find((x) => x.id === it.id);
        if (!it.status || !t || t.status === it.status) continue;
        try { await TB.api("PATCH", "/api/v1/issues/" + it.id, { status: it.status, if_updated_at: t.updated_at }); } catch (e) { /* остаётся статус правила */ }
      }
    };
    TB.run(back().catch(failures(items)).catch((e) => TB.refresh().then(() => { throw e; })), T("js.app.undone"));
  }

  // группа встаёт подряд, в прежнем порядке
  function rank(ids, anchor, after, say) {
    let chain = Promise.resolve();
    let prev = anchor, first = true;
    for (const id of ids) {
      const body = {};
      body[first ? (after ? "after" : "before") : "after"] = prev;
      chain = chain.then(() => TB.api("POST", "/api/v1/issues/" + id + "/move", body));
      prev = id; first = false;
    }
    TB.run(chain, ids.length > 1 ? Tn("js.move.n_reranked", ids.length) : say ? T("js.move.reranked") : "");
  }

  let drag = null;
  const chip = document.createElement("div");
  chip.className = "drag-chip";
  const blank = new Image();
  blank.src = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7";
  const el = (tag, cls, text) => {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    n.textContent = text;
    return n;
  };
  // плашка за курсором: одна задача — номер и название, несколько — число; у эпика оба
  function paint() {
    if (!drag) return;
    const box = el("div", "", "");
    const epic = drag.epic;
    const list = drag.list;
    const many = !!drag.head || !!epic || drag.items.length > 1;
    if (many && list && list.length) box.append(el("span", "n", String(list.length)));
    if (drag.head) box.append(el("b", "", drag.head.querySelector("a").textContent), el("span", "t", drag.head.querySelector(".grp-name").textContent));
    else if (epic) box.append(el("b", "", epic.handle), el("span", "t", !list ? epic.title : list.length ? epic.title : T("js.app.nothing_to_move")));
    else if (many) box.append(el("span", "t", Tn("js.move.n_issues", list.length)));
    else box.append(el("b", "", drag.items[0].handle), el("span", "t", drag.items[0].title));
    const sp = (list || []).reduce((n, it) => n + (it.sp || 0), 0);
    if (sp) box.append(el("small", "", sp + " SP"));
    chip.classList.toggle("many", many);
    chip.replaceChildren(box);
    if (!chip.isConnected) document.body.append(chip);
  }
  const place = (e) => { chip.style.left = e.clientX + "px"; chip.style.top = e.clientY + "px"; };

  // автопрокрутка у краёв: тем быстрее, чем ближе
  const EDGE = 48, STEP = 16;
  let pull = 0, frame = 0;
  function scroll() {
    if (pull) window.scrollBy(0, pull);
    frame = drag ? requestAnimationFrame(scroll) : 0;
  }
  function edge(y) {
    const header = document.querySelector("header.top");
    const top = (header ? Math.max(header.getBoundingClientRect().bottom, 0) : 0) + EDGE, bottom = window.innerHeight - EDGE;
    pull = y < top ? -Math.min(STEP, (top - y) / 3) : y > bottom ? Math.min(STEP, (y - bottom) / 3) : 0;
  }
  document.addEventListener("dragover", (e) => { if (drag) { place(e); edge(e.clientY); } });

  // Что скажет сервер о цели, спрашивается пробным прогоном: правила остаются у него.
  async function verdict(to, list) {
    const ids = list.filter((it) => movable(it, to)).map((it) => it.id);
    if (!ids.length) return null;
    const sprint = to === "backlog" || to.startsWith("from:") ? "backlog" : to;
    try {
      const res = await TB.api("POST", "/api/v1/issues/bulk", { ids, sprint, dry_run: true, ack_warnings: true });
      const through = sprint === "backlog" && list.find((it) => it.via);
      return { res, note: through ? T("js.move.returns", through.via) : "" };
    } catch (e) {
      try { failures(list)(e); } catch (x) { return { why: x.message }; }
    }
  }
  function judge(d) {
    const tos = new Set([...main.querySelectorAll("[data-drop-to]")].map((z) => z.dataset.dropTo).filter(Boolean));
    cells();
    for (const to of tos) verdict(to, d.list || d.items).then((v) => { if (drag === d && v) { d.verdicts[to] = v; cells(); } });
  }
  // ячейка полосы: сколько станет в спринте, или почему он не примет
  function cells() {
    for (const c of main.querySelectorAll(".drop-cell")) {
      const to = c.dataset.dropTo, own = c.dataset.sprint;
      const add = (drag.list || drag.items).filter((it) => movable(it, to) && it.at !== own).reduce((n, it) => n + (it.sp || 0), 0);
      const total = Number(c.dataset.load) + add;
      const v = drag.verdicts[to], why = v && v.why;
      c.classList.toggle("no", !!why || !drag.items.some((it) => movable(it, to)));
      c.querySelector("span").textContent = why || (c.dataset.cap ? T("js.move.will_be_cap", total, c.dataset.cap) : T("js.move.will_be", total));
      c.title = why || "";
    }
  }

  const marks = ["over-drop", "over-no", "drop-before", "drop-after"];
  const unmark = () => {
    main.querySelectorAll("." + marks.join(", .")).forEach((x) => x.classList.remove(...marks));
    main.querySelectorAll(".drop-say").forEach((x) => x.remove());
  };
  function say(zone, text, bad) {
    if (!text || zone.classList.contains("drop-cell")) return;
    zone.append(el("p", "drop-say" + (bad ? " no" : ""), text));
  }
  const overlays = () => main.querySelectorAll("[data-drop-bar], [data-plan-drop]");
  function end() {
    drag = null;
    pull = 0;
    chip.remove();
    unmark();
    document.body.classList.remove("dnd");
    main.querySelectorAll(".dragging").forEach((x) => x.classList.remove("dragging"));
    overlays().forEach((z) => { z.hidden = true; z.classList.remove("over"); });
  }

  main.addEventListener("dragstart", (e) => {
    const from = e.target.nodeType === 1 ? e.target : e.target.parentElement;
    const head = from.closest(".grp-h[draggable=true]");
    const row = head ? null : from.closest("li[data-at][draggable=true]");
    if (!head && !row) return;
    let rows;
    if (head) rows = [...head.closest("[data-group]").querySelectorAll("li[data-at]")];
    else {
      const box = row.querySelector("input.pick");
      rows = box && box.checked ? [...main.querySelectorAll("li[data-at]")].filter((r) => r.querySelector("input.pick:checked")) : [row];
    }
    const items = rows.map(item);
    const epics = !head && items.some((it) => standsFor(it, "next"));
    const epic = epics && items.length === 1 ? items[0] : null;
    drag = { head, rows, items, epics, epic, list: epics ? null : items, verdicts: {} };
    (head ? [head, ...rows] : rows).forEach((r) => r.classList.add("dragging"));
    document.body.classList.add("dnd");
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", items.map((it) => it.id).join(","));
    e.dataTransfer.setDragImage(blank, 0, 0);
    place(e);
    paint();
    frame = frame || requestAnimationFrame(scroll);
    const d = drag;
    if (epics) {
      expand(items, "next").then((list) => {
        if (drag !== d) return;
        d.list = list.filter((it) => it.at !== undefined);
        paint();
        judge(d);
      }).catch(() => {});
    } else judge(d);
    overlays().forEach((z) => { if (!z.matches("[data-plan-drop]") || items.every((it) => it.at === "" || it.at === "next")) z.hidden = false; });
  });
  main.addEventListener("dragend", end);

  function target(e) {
    if (!drag) return null;
    const row = e.target.closest && e.target.closest("li[data-at]");
    const scope = row && row.closest("[data-rank]");
    if (scope && !drag.head && !row.hasAttribute("data-noplan") && !drag.rows.includes(row) && drag.rows.every((r) => r.closest("[data-rank]") === scope)) {
      return { row, scope };
    }
    const zone = e.target.closest && e.target.closest("[data-drop-to]");
    if (!zone) return null;
    const to = zone.dataset.dropTo;
    if (drag.epics && drag.list && !drag.list.length && drag.items.every((it) => standsFor(it, to))) return { empty: true };
    if (!drag.items.some((it) => movable(it, to))) return null;
    return { zone, to, verdict: drag.verdicts[to] };
  }
  const below = (e, row) => e.clientY > row.getBoundingClientRect().top + row.offsetHeight / 2;
  main.addEventListener("dragover", (e) => {
    if (!drag) return;
    const t = target(e);
    unmark();
    const z = main.querySelector("[data-plan-drop]");
    if (z) z.classList.toggle("over", !!t && !!t.to && isSprint(t.to));
    if (!t) return;
    const v = t.verdict;
    if (v && v.why) {
      e.dataTransfer.dropEffect = "none";
      t.zone.classList.add("over-no");
      say(t.zone, v.why, true);
      return;
    }
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (t.row) t.row.classList.add(below(e, t.row) ? "drop-after" : "drop-before");
    else if (t.zone) {
      t.zone.classList.add("over-drop");
      say(t.zone, v && v.note);
    }
  });
  main.addEventListener("drop", (e) => {
    const t = target(e);
    if (!t) return;
    e.preventDefault();
    const d = drag, after = t.row && below(e, t.row);
    end();
    if (t.row) rank(d.items.map((it) => it.id), Number(t.row.dataset.id), after, t.scope.dataset.rank === "say");
    else if (t.empty) TB.say(T("js.app.nothing_to_move"));
    else move(d.items, t.to);
  });

  // заголовок эпика берётся целиком, если хоть одну его строку можно таскать
  function grips() {
    for (const head of main.querySelectorAll(".grp-h.grp-epic")) {
      if (head.draggable || !head.closest("[data-group]").querySelector("li[data-at][draggable=true]")) continue;
      head.draggable = true;
      const grip = document.createElement("span");
      grip.className = "grip";
      grip.setAttribute("aria-hidden", "true");
      head.prepend(grip);
    }
    // иначе за название браузер тащит ссылку, а не строку
    for (const a of main.querySelectorAll("li[data-at] a, .grp-h a")) a.draggable = false;
  }
  grips();
  TB.hooks.push({ save: () => null, restore: () => { grips(); why(); } });

  // «В бэклог» нельзя — кнопка говорит почему до нажатия
  let asked = 0;
  async function why() {
    const btn = main.querySelector(":is([data-bulk], [data-board-bar]) [data-bulk-sprint-remove]");
    if (!btn) return;
    const bar = btn.closest("[data-bulk], [data-board-bar]"), t = ++asked;
    const items = [...main.querySelectorAll("input.pick:checked")].map((c) => c.closest("[data-at]")).filter(Boolean).map(item);
    const v = items.length ? await verdict("backlog", items) : null;
    if (t !== asked) return;
    bar.querySelectorAll(".bar-why").forEach((x) => x.remove());
    if (v && v.why) {
      btn.setAttribute("aria-disabled", "true");
      btn.title = v.why;
      bar.append(el("p", "bar-why", v.why));
    } else btn.removeAttribute("aria-disabled");
  }
  main.addEventListener("change", (e) => { if (e.target.matches("input.pick")) why(); });

  // карточки доски тащит app.js; отсюда им только панель «Бэклог»
  let cards = null;
  main.addEventListener("dragstart", (e) => {
    const card = e.target.closest && e.target.closest(".card[data-at]");
    if (!card) return;
    const box = card.querySelector("input.pick");
    const rows = box && box.checked ? [...main.querySelectorAll(".card[data-at]")].filter((x) => x.querySelector("input.pick:checked")) : [card];
    const d = cards = { items: rows.map(item).filter((it) => movable(it, "backlog")) };
    if (d.items.length) verdict("backlog", d.items).then((v) => { d.verdict = v; });
    // несколько карточек: вместо снимка одной — их число за курсором
    if (rows.length > 1) {
      e.dataTransfer.setDragImage(blank, 0, 0);
      const box = el("div", "", "");
      box.append(el("span", "n", String(rows.length)), el("span", "t", Tn("js.move.n_issues", rows.length)));
      chip.classList.add("many");
      chip.replaceChildren(box);
      place(e);
      document.body.append(chip);
    }
  });
  main.addEventListener("dragend", () => { if (cards) { unmark(); chip.remove(); } cards = null; });
  document.addEventListener("dragover", (e) => { if (cards) place(e); });
  const panel = (e) => cards && cards.items.length && e.target.closest("[data-backlog-panel]");
  main.addEventListener("dragover", (e) => {
    if (!cards) return;
    unmark();
    const p = panel(e), v = cards.verdict;
    if (!p) return;
    if (v && v.why) {
      e.dataTransfer.dropEffect = "none";
      p.classList.add("over-no");
      say(p, v.why, true);
      return;
    }
    e.preventDefault();
    p.classList.add("over-drop");
    say(p, v && v.note);
  });
  main.addEventListener("drop", (e) => {
    if (!panel(e)) return;
    e.preventDefault();
    const items = cards.items;
    cards = null;
    unmark();
    chip.remove();
    move(items, "backlog");
  });

  window.TBMove = { item, rowOf, move, expandIDs };
})();
