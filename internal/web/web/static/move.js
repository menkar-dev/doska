// Перенос задач в спринт и обратно: /backlog, /sprints, /sprints/plan.
// Строка — li[data-at] ("" — бэклог, "next", номер спринта), цель — [data-drop-to] ("backlog", "next", номер, "from:номер").
(function () {
  "use strict";
  const T = window.t, Tn = window.tn;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB) return;

  const item = (r) => ({ id: Number(r.dataset.id), at: r.dataset.at, atName: r.dataset.atName, type: r.dataset.type,
    handle: r.dataset.handle, status: r.dataset.status, label: r.dataset.statusLabel, updated: r.dataset.updated });
  const rowOf = (id) => main.querySelector('li[data-at][data-id="' + id + '"]');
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
          status: t.status, label: t.status_label, updated: t.updated_at });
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
    TB.sayUndo(message(rec), () => undo(rec));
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
  const badge = document.createElement("div");
  badge.className = "drag-count";
  function count() {
    if (!drag || !drag.counted) return;
    badge.textContent = drag.count ? Tn("js.move.n_issues", drag.count) : T("js.app.nothing_to_move");
    if (!badge.isConnected) document.body.append(badge);
  }
  function place(e) {
    badge.style.left = e.clientX + 14 + "px";
    badge.style.top = e.clientY + 14 + "px";
  }
  document.addEventListener("dragover", (e) => { if (drag) place(e); });

  const marks = ["over-drop", "drop-before", "drop-after"];
  const unmark = () => main.querySelectorAll("." + marks.join(", .")).forEach((x) => x.classList.remove(...marks));
  const overlays = () => main.querySelectorAll("[data-drop-bar], [data-plan-drop]");
  function end() {
    drag = null;
    badge.remove();
    unmark();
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
    drag = { head, rows, items, epics, count: items.length, counted: !epics && (!!head || items.length > 1) };
    (head ? [head, ...rows] : rows).forEach((r) => r.classList.add("dragging"));
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", items.map((it) => it.id).join(","));
    place(e);
    count();
    const d = drag;
    if (epics) {
      expand(items, "next").then((list) => {
        if (drag !== d) return;
        d.count = list.filter((it) => it.at !== undefined).length;
        d.counted = true;
        count();
      }).catch(() => {});
    }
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
    if (drag.epics && drag.counted && !drag.count && drag.items.every((it) => standsFor(it, to))) return { empty: true };
    return drag.items.some((it) => movable(it, to)) ? { zone, to } : null;
  }
  const below = (e, row) => e.clientY > row.getBoundingClientRect().top + row.offsetHeight / 2;
  main.addEventListener("dragover", (e) => {
    if (!drag) return;
    const t = target(e);
    unmark();
    const z = main.querySelector("[data-plan-drop]");
    if (z) z.classList.toggle("over", !!t && !!t.to && isSprint(t.to));
    if (!t) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    if (t.row) t.row.classList.add(below(e, t.row) ? "drop-after" : "drop-before");
    else if (t.zone) t.zone.classList.add("over-drop");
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
      grip.className = "handle";
      grip.setAttribute("aria-hidden", "true");
      grip.textContent = "⋮⋮";
      head.prepend(grip);
    }
  }
  grips();
  TB.hooks.push({ save: () => null, restore: grips });

  window.TBMove = { item, rowOf, move, expandIDs };
})();
