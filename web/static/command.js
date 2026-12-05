// Окно команды (DOSKA-72, слайс C3, docs/youtrack-ux-spec.md §4.4). Ctrl+Alt+J открывает окно над
// выбранными задачами (нет выбора — задача под курсором или открытая), Ctrl+Alt+K — с последней
// командой. Разбор и пробный прогон — на сервере: POST /api/command (dry_run), подсказка —
// GET /api/command/suggest; клиент ничего не разбирает и не угадывает правил.
//
// Главное правило: «Apply» применяет то, что показал предпросмотр. Предпросмотр помнит строку, набор
// задач и признак «метки созданы по явному выбору»; любое изменение строки сразу делает его
// устаревшим (Apply гаснет), свежий прогон уходит через 250 мс. Apply шлёт запомненную команду, а не
// заново прочитанное поле, и включён, только если запомненная строка равна текущей.
// Окно — role=dialog, aria-modal: фокус заперт внутри, Esc закрывает (первым — список подсказок),
// после закрытия фокус возвращается на вызвавший элемент. Тексты с сервера — только textContent.
(function () {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  if (!TB) return;
  const PREVIEW_MS = 250;
  const SUGGEST_MS = 150;
  const BEFORE_MAX = 500; // как потолок пакета на сервере
  const LAST_KEY = "tb.command.last";
  // [ключ сообщения, поле шага разбора (steps[].field), значение, цвет]. Показываем только то, что названо
  // в шагах: пробный прогон отдаёт задачи без decorate (нет parent и тегов), и остальное было бы ложью.
  const FIELDS = [
    ["f_state", "status", (t) => t.status_label, (t) => t.status_color],
    ["f_assignee", "assignee", (t) => t.assignee],
    ["f_priority", "priority", (t) => t.priority_label || (t.priority != null ? "P" + t.priority : "")],
    ["f_sprint", "sprint", (t) => t.sprint],
    ["f_release", "fix_version", (t) => t.fix_version],
    ["f_type", "type", (t) => t.type],
    ["f_estimate", "estimate", (t) => (t.estimate == null ? "" : String(t.estimate))],
    ["f_parent", "parent", null],
  ];

  let dlg = null; // состояние открытого окна
  let seq = 0;

  const toRunes = (s, u) => Array.from(s.slice(0, u)).length;
  const toUnits = (s, n) => Array.from(s).slice(0, n).join("").length;
  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  const lsGet = () => { try { return localStorage.getItem(LAST_KEY) || ""; } catch (_) { return ""; } };
  const lsSet = (v) => { try { localStorage.setItem(LAST_KEY, v); } catch (_) { /* приватный режим */ } };

  // ---------- цель: выбор, иначе строка под курсором, иначе открытая задача ----------
  const handleOf = (node) => {
    const row = node.closest("tr, li, .card");
    const a = row && row.querySelector("a.tid");
    return a ? a.textContent.trim() : "";
  };
  function collectTargets() {
    const main = document.getElementById("main");
    if (!main) return [];
    const picked = [...main.querySelectorAll("input.pick:checked")];
    if (picked.length) return picked.map((c) => ({ id: Number(c.value), ref: Number(c.value), label: handleOf(c) }));
    const cur = main.querySelector(".kb-cur");
    if (cur) {
      const a = cur.matches("a.tid") ? cur : cur.querySelector("a.tid");
      if (a) return [{ id: null, ref: a.textContent.trim(), label: a.textContent.trim() }];
    }
    const art = main.querySelector("[data-task]");
    if (art && Number(art.dataset.task)) {
      const a = art.querySelector(".tid.cur");
      return [{ id: Number(art.dataset.task), ref: Number(art.dataset.task), label: a ? a.textContent.trim() : "" }];
    }
    return [];
  }

  // ---------- открыть / закрыть ----------
  function open(prefill) {
    if (dlg) { dlg.input.focus(); return; }
    const targets = collectTargets();
    if (!targets.length) { TB.say(T("js.command.no_target"), true); return; }
    build(targets, prefill || "");
  }

  function setInert(on) {
    for (const n of document.querySelectorAll("header.top, #main, footer.foot")) {
      if (on) n.setAttribute("inert", ""); else n.removeAttribute("inert");
    }
  }

  function close() {
    if (!dlg) return;
    const d = dlg;
    dlg = null;
    clearTimeout(d.pt); clearTimeout(d.st);
    d.pseq = -1; d.sseq = -1;
    document.removeEventListener("focusin", d.onFocusIn);
    if (d.onKey) document.removeEventListener("keydown", d.onKey, true);
    if (d.root) d.root.remove();
    setInert(false);
    // Вернуть фокус тому, кто вызвал; если его уже нет (страница перерисована) — на кнопку «Command».
    let back = d.opener && d.opener.isConnected && d.opener.offsetParent !== null && d.opener !== document.body ? d.opener : null;
    if (!back && d.opener !== document.body) back = document.querySelector("header.top [data-command-open]");
    if (back) back.focus();
  }

  // ---------- построение окна ----------
  function build(targets, prefill) {
    const n = ++seq;
    const d = {
      n, targets, opener: document.activeElement || document.body,
      before: new Map(),   // id -> задача до команды (небольшие наборы)
      agreed: new Set(),   // метки, созданные явным выбором «+ create label»
      prev: null,          // последний завершённый предпросмотр
      busy: false, pt: 0, st: 0, pseq: 0, sseq: 0, items: [], active: -1, explicit: false, shownQ: null, shownSel: 0,
    };
    dlg = d;
    try { construct(d, n, targets, prefill); } catch (e) { close(); throw e; }
  }

  function construct(d, n, targets, prefill) {
    const root = el("div");
    root.id = "cmd-root";
    const dim = el("div", "yt-dim");
    const box = el("section", "yt-cmd");
    box.tabIndex = -1; // щелчок по пустому месту окна оставляет фокус внутри
    box.addEventListener("mousedown", (e) => { if (!e.target.closest("input, textarea, button, a, .cmd-pop")) { e.preventDefault(); box.focus(); } });
    box.setAttribute("role", "dialog");
    box.setAttribute("aria-modal", "true");
    const title = el("h2", null, T("js.command.title"));
    title.id = "cmd-title-" + n;
    box.setAttribute("aria-labelledby", title.id);
    const head = el("header");
    d.to = el("span", "to");
    head.append(title, d.to);

    const body = el("div", "body");
    const q = el("div", "yt-query focus");
    const input = el("input");
    input.type = "text";
    input.id = "cmd-input-" + n;
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = T("js.command.placeholder");
    input.setAttribute("aria-label", T("js.command.input_label"));
    const listId = "cmd-list-" + n;
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-haspopup", "listbox");
    input.setAttribute("aria-controls", listId);
    input.setAttribute("aria-expanded", "false");
    q.append(input);
    const pop = el("div", "cmd-pop");
    pop.hidden = true;
    const list = el("div");
    list.id = listId;
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", T("js.command.suggest_label"));
    pop.append(list);

    const prevBox = el("div", "prev");
    prevBox.setAttribute("aria-live", "polite");
    d.prevBox = prevBox;
    const ph = el("h4", null, T("js.command.preview"));
    d.note = el("p", "note");
    d.rows = el("ul");
    d.sprints = el("p", "note");
    prevBox.append(ph, d.note, d.rows, d.sprints);

    const cmt = el("textarea", "cmt");
    cmt.rows = 2;
    cmt.placeholder = T("js.command.comment");
    cmt.setAttribute("aria-label", T("js.command.comment"));
    body.append(q, pop, prevBox, cmt);

    const foot = el("footer");
    const help = el("span", "help");
    help.setAttribute("aria-hidden", "true");
    [["Tab", "complete"], ["Ctrl Enter", "apply"], ["Esc", "cancel"], ["Ctrl Alt K", "last"]].forEach(([k, w]) => {
      const s = el("span");
      s.append(el("span", "yt-kbd", k), " " + T("js.command.k_" + w));
      help.append(s);
    });
    const cancel = el("button", "yt-btn", T("js.command.cancel"));
    cancel.type = "button";
    const apply = el("button", "yt-btn primary");
    apply.type = "button";
    foot.append(help, cancel, apply);
    box.append(head, body, foot);
    root.append(dim, box);
    document.body.append(root);
    setInert(true);
    Object.assign(d, { root, box, input, pop, list, cmt, apply, cancel, q });

    input.value = prefill;
    paintTo();
    paintApply();
    input.focus();
    input.setSelectionRange(prefill.length, prefill.length);

    d.onFocusIn = (e) => { if (dlg === d && !box.contains(e.target) && !e.target.closest("#ack-dialog")) input.focus(); };
    document.addEventListener("focusin", d.onFocusIn);
    dim.addEventListener("click", close);
    cancel.addEventListener("click", close);
    apply.addEventListener("click", () => doApply(d));
    wire(d);
    loadBefore(d);
    if (prefill.trim()) preview(d, 0); else paintPreview(d);
  }

  // «Было» нужно только для показа изменений; не пришло — строка покажет итог без стрелки.
  // Числовые номера — одним запросом списком (поиск по id), ключ (задача под курсором) — отдельным.
  async function loadBefore(d) {
    const note = (task, t) => {
      if (t && t.id == null) t.id = task.id;
      if (t && !t.label) t.label = task.key || "#" + task.id;
      d.before.set(task.id, task);
    };
    try {
      const nums = d.targets.filter((t) => typeof t.ref === "number").map((t) => t.ref);
      if (nums.length) {
        const r = await TB.api("GET", "/api/search?archived_projects=1&limit=" + BEFORE_MAX + "&jql=" + encodeURIComponent("id in (" + nums.join(",") + ")"));
        for (const task of r.tasks || []) note(task, d.targets.find((t) => t.ref === task.id));
      }
      await Promise.all(d.targets.filter((t) => typeof t.ref !== "number").map(async (t) => {
        note(await TB.api("GET", "/api/tasks/" + encodeURIComponent(t.ref)), t);
      }));
    } catch (_) { /* без «было» */ }
    if (dlg !== d) return;
    paintTo();
    if (d.prev) paintPreview(d);
  }

  function paintTo() {
    const d = dlg;
    const labels = d.targets.map((t) => t.label || (t.id != null ? "#" + t.id : t.ref));
    const shown = labels.slice(0, 6).join(", ") + (labels.length > 6 ? ", " + T("js.command.more", labels.length - 6) : "");
    d.to.textContent = labels.length === 1 ? T("js.command.to_one", shown) : T("js.command.to_many", labels.length, shown);
  }

  // ---------- предпросмотр ----------
  // ref — номер или ключ (задача под курсором известна только по ключу): сервер принимает и то и другое.
  // Он же — ключ набора для сверки предпросмотра, поэтому после чтения «было» не меняется.
  const idRefs = (d) => d.targets.map((t) => t.ref);
  const targetsKey = (d) => idRefs(d).join(",");

  function payload(d, cmd, dry, create) {
    // Предпросмотр ничего не пишет, поэтому предупреждения DoR/DoD в нём приняты: спросим при Apply.
    return { ids: idRefs(d), command: cmd, comment: d.cmt.value.trim(), author: TB.owner, dry_run: dry, create_labels: create, ...(dry ? { ack_warnings: true } : {}) };
  }

  function preview(d, ms) {
    clearTimeout(d.pt);
    d.pseq++;
    d.stale = true;
    if (!d.input.value.trim()) { d.prev = null; d.stale = false; paintPreview(d); paintApply(); return; }
    paintApply();
    paintWait(d);
    d.pt = setTimeout(() => runPreview(d), ms);
  }

  async function runPreview(d) {
    const me = ++d.pseq;
    const cmd = d.input.value;
    const key = targetsKey(d);
    let create = false;
    let out = await dry(d, cmd, create);
    // Метка, которой нет: сервер отказывает, пока её не создали явным выбором. Выбрана — повторяем
    // пробный прогон с create_labels (он ничего не пишет); не выбрана — отказ остаётся и объясняется.
    const miss = out.error && out.error.data && out.error.data.unknown_labels;
    if (miss && miss.length && miss.every((m) => d.agreed.has(m))) {
      create = true;
      out = await dry(d, cmd, create);
    }
    if (dlg !== d || me !== d.pseq) return; // строку набрали дальше, пока ждали ответ
    d.prev = { cmd, key, create, ...out };
    d.stale = false;
    paintPreview(d);
    paintApply();
  }

  async function dry(d, cmd, create) {
    try {
      const res = await TB.api("POST", "/api/command", payload(d, cmd, true, create));
      return { res };
    } catch (error) {
      return { error };
    }
  }

  // Пока идёт новый прогон, прежний предпросмотр остаётся на виду, но приглушён: Apply к нему не относится.
  function paintWait(d) {
    d.prevBox.classList.add("stale");
    d.prevBox.setAttribute("aria-busy", "true");
    if (!d.rows.children.length) { d.note.className = "note"; d.note.textContent = T("js.command.preview_wait"); }
    d.root.dataset.state = "wait";
  }

  function pill(text, color) {
    const p = el("span", "pill", text);
    if (color) p.style.setProperty("--st", color);
    return p;
  }

  function changes(before, after, steps) {
    const out = [];
    const named = new Map();
    for (const st of steps || []) named.set(st.field, st.value);
    for (const [key, field, get, color] of FIELDS) {
      if (!named.has(field)) continue;
      const span = el("span", "chg");
      span.append(el("span", "f", T("js.command." + key)), " ");
      if (!get) { // parent: «стало» — ключ из разбора сервера, «было» не показываем
        span.append(el("span", named.get(field) ? "v" : "muted", named.get(field) || T("js.command.none")));
        out.push(span);
        continue;
      }
      const a = before ? get(before) || "" : null, b = get(after) || "";
      if (before && a === b) continue;
      const show = (v, t) => (color ? pill(v || "—", t && color(t)) : el("span", v ? "v" : "muted", v || T("js.command.none")));
      if (before) span.append(show(a, before), " → ");
      span.append(show(b, after));
      out.push(span);
    }
    // Метки: пробный прогон отдаёт задачи без тегов (они дописываются отдельным проходом по базе),
    // поэтому берём разбор сервера (steps): что добавляется и что снимается, с учётом того, что уже есть.
    const have = new Set((before && before.tags) || []);
    for (const st of steps || []) {
      const add = st.field === "add_labels", rem = st.field === "remove_labels";
      if (!add && !rem) continue;
      if ((add && have.has(st.value)) || (rem && before && !have.has(st.value))) continue;
      const s = el("span", "chg");
      s.append(el("span", "tag", (add ? "+#" : "−#") + st.value));
      out.push(s);
    }
    return out;
  }

  function paintPreview(d) {
    d.prevBox.classList.remove("stale");
    d.prevBox.removeAttribute("aria-busy");
    d.rows.textContent = "";
    d.sprints.textContent = "";
    d.note.className = "note";
    const p = d.prev;
    if (!p) {
      d.note.textContent = T("js.command.preview_empty");
      d.root.dataset.state = "empty";
      return;
    }
    if (p.res) {
      d.note.textContent = "";
      d.root.dataset.state = "ok";
      const after = new Map((p.res.tasks || []).map((t) => [t.id, t]));
      if (d.targets.length === 1 && d.targets[0].id == null && p.res.tasks && p.res.tasks.length === 1) d.targets[0].id = p.res.tasks[0].id;
      for (const t of d.targets) {
        const a = after.get(t.id);
        if (a && !t.label) t.label = a.key || "#" + a.id;
        const li = row(t, true);
        if (a) {
          const ch = changes(d.before.get(t.id), a, p.res.steps);
          if (ch.length) ch.forEach((c) => li.append(c)); else li.append(el("span", "muted", T("js.command.no_change")));
        }
        d.rows.append(li);
      }
      for (const s of p.res.sprints || []) d.sprints.append(el("span", "sprintsp", T("js.command.sprint_sp", s.name, s.points_before, s.points_after)), " ");
      paintTo();
      return;
    }
    const e = p.error, data = (e && e.data) || {};
    if (data.failures && data.failures.length) {
      d.root.dataset.state = "refused";
      const bad = new Map(data.failures.map((f) => [f.id, f.error]));
      const lone = d.targets.length === 1 && bad.size === 1 ? data.failures[0].error : undefined;
      d.note.textContent = T("js.command.preview_refused", bad.size, d.targets.length);
      d.note.className = "note bad";
      for (const t of d.targets) {
        const why = bad.has(t.id) ? bad.get(t.id) : (t.id == null ? lone : undefined);
        const li = row(t, why == null);
        if (why != null) li.append(el("span", "why", why));
        d.rows.append(li);
      }
      return;
    }
    d.root.dataset.state = "error";
    d.note.className = "note bad";
    d.note.textContent = "";
    if (data.unknown_labels && data.unknown_labels.length) {
      d.note.textContent = T("js.command.unknown_label", data.unknown_labels.join(", "));
    } else if (data.offset != null) {
      // Ошибка разбора: позиция (с единицы), причина и то, что ждали; виноватое место выделено.
      d.note.append(el("span", "msg", T("js.command.err_at", data.offset + 1, data.error || (e && e.message) || "")));
      const rs = Array.from(p.cmd);
      const i = Math.min(data.offset, rs.length);
      const j = Math.min(i + Math.max(data.length || 0, 1), rs.length);
      const code = el("code", "cmd-ctx");
      code.append(rs.slice(Math.max(0, i - 24), i).join(""), el("mark", null, rs.slice(i, j).join("") || "␀"), rs.slice(j, j + 24).join(""));
      d.note.append(code);
      if (data.expected && data.expected.length) d.note.append(el("span", "exp", T("js.command.expected", data.expected.join(", "))));
    } else {
      d.note.textContent = T("js.command.preview_failed", (e && e.message) || "") + " ";
      const retry = el("button", "yt-btn", T("js.command.retry"));
      retry.type = "button";
      retry.addEventListener("click", () => preview(d, 0));
      d.note.append(retry);
    }
  }

  function row(t, ok) {
    const li = el("li");
    const mark = el("span", ok ? "ok" : "no", ok ? "✓" : "✗");
    mark.setAttribute("role", "img");
    mark.setAttribute("aria-label", T(ok ? "js.command.ok" : "js.command.no"));
    li.append(mark);
    const a = el("a", "tid", t.label || (t.id != null ? "#" + t.id : t.ref));
    a.href = "/browse/" + encodeURIComponent(t.label || (t.id != null ? t.id : t.ref));
    a.target = "_blank";
    a.rel = "noopener";
    li.append(a);
    return li;
  }

  // ---------- Apply ----------
  // Свежий предпросмотр именно этой строки и именно этого набора, без отказов, и не в полёте запрос.
  function fresh(d) {
    const p = d.prev;
    return !!p && !d.stale && p.cmd === d.input.value && p.key === targetsKey(d);
  }
  const canApply = (d) => fresh(d) && !!d.prev.res && !d.busy;

  function paintApply() {
    const d = dlg;
    if (!d) return;
    const n = d.targets.length;
    d.apply.textContent = T("js.command.apply", n);
    const ok = canApply(d);
    d.apply.disabled = !ok;
    if (ok) { d.apply.removeAttribute("title"); return; }
    let why = "js.command.off_stale";
    if (!d.input.value.trim()) why = "js.command.off_empty";
    else if (fresh(d) && d.prev.error) why = "js.command.off_refused";
    d.apply.title = T(why);
  }

  async function doApply(d) {
    if (dlg !== d || d.busy) return;
    if (!canApply(d)) {
      // Строка ушла вперёд предпросмотра: не применяем вслепую, просим свежий прогон сразу.
      if ((!fresh(d) || d.prev.error) && d.input.value.trim()) preview(d, 0);
      return;
    }
    const p = d.prev; // применяем то, что показал предпросмотр
    d.busy = true;
    d.input.readOnly = d.cmt.readOnly = true; // пока идёт запись, строка и комментарий не меняются
    paintApply();
    try {
      const res = await TB.ack((x) => TB.api("POST", "/api/command", { ...payload(d, p.cmd, false, p.create), ...x }));
      lsSet(p.cmd);
      for (const c of document.querySelectorAll("#main input.pick:checked")) {
        c.checked = false;
        c.dispatchEvent(new Event("change", { bubbles: true }));
      }
      close();
      TB.say(T("js.command.applied", res.count != null ? res.count : p.res.count));
      TB.refresh();
    } catch (e) {
      if (dlg !== d) return;
      if (e.cancelled) { // отказ в диалоге DoR/DoD: окно остаётся как было
        d.busy = false;
        d.input.readOnly = d.cmt.readOnly = false;
        paintApply();
        return;
      }
      // Между прогоном и записью что-то изменилось: показываем ответ сервера как предпросмотр и ждём решения.
      d.busy = false;
      d.input.readOnly = d.cmt.readOnly = false;
      d.prev = { cmd: p.cmd, key: p.key, create: p.create, error: e };
      d.stale = false;
      paintPreview(d);
      paintApply();
      TB.say(T("js.command.apply_failed", e.message), true);
    }
  }

  // ---------- подсказка (combobox по образцу jqlsuggest.js) ----------
  function wire(d) {
    const { input, pop, list, root, cmt } = d;
    const isOpen = () => !pop.hidden;

    function closePop() {
      clearTimeout(d.st);
      pop.hidden = true;
      pop.classList.remove("yt-pop");
      d.active = -1;
      d.explicit = false;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    }
    function cancelAsk() { d.sseq++; if (d.ctl) d.ctl.abort(); }

    function mark() {
      const opts = list.querySelectorAll(".opt");
      opts.forEach((o, i) => o.classList.toggle("cur", i === d.active));
      if (d.active >= 0 && opts[d.active]) {
        input.setAttribute("aria-activedescendant", opts[d.active].id);
        opts[d.active].scrollIntoView({ block: "nearest" });
      } else input.removeAttribute("aria-activedescendant");
    }
    function groupHead(text) {
      const g = el("div", "grp", text);
      g.setAttribute("role", "presentation");
      return g;
    }
    function render(res) {
      list.textContent = "";
      d.items = res.items || [];
      if (d.items.length) {
        list.append(groupHead(res.context === "value" && res.field ? T("js.command.values_of", res.field) : T("js.command.words")));
      }
      d.items.forEach((it, i) => {
        const o = el("div", "opt");
        o.id = list.id + "-" + i;
        o.setAttribute("role", "option");
        o.dataset.index = String(i);
        if (it.kind === "create") o.append(el("span", "muted", it.text));
        else if (it.kind === "value" && it.category && it.color) o.append(pill(it.text, it.color));
        else o.append(el("span", "ot", it.text));
        const right = [];
        if (it.kind === "create") right.push(T("js.command.creates_label"));
        else if (it.kind === "value" && it.category) right.push(it.category);
        if (it.count != null) right.push(String(it.count));
        const note = right.length ? right.join(" · ") : (it.hint || "");
        if (note) o.append(el("span", "oh", note));
        list.append(o);
      });
      d.active = d.items.length ? 0 : -1;
      d.explicit = false;
      d.shownQ = d.askQ;
      d.shownSel = d.askSel;
      const open = d.items.length > 0;
      pop.hidden = !open;
      pop.classList.toggle("yt-pop", open);
      input.setAttribute("aria-expanded", open ? "true" : "false");
      mark();
    }
    async function ask() {
      if (d.ctl) d.ctl.abort();
      d.ctl = new AbortController();
      const me = ++d.sseq;
      const q = input.value;
      const sel = input.selectionStart == null ? q.length : input.selectionStart;
      d.askQ = q;
      d.askSel = sel;
      let res;
      try {
        const r = await fetch("/api/command/suggest?q=" + encodeURIComponent(q) + "&pos=" + toRunes(q, sel), { signal: d.ctl.signal, headers: { Accept: "application/json" } });
        if (!r.ok) throw new Error(String(r.status));
        res = await r.json();
      } catch (e) {
        if (e.name !== "AbortError" && me === d.sseq) closePop();
        return;
      }
      if (dlg !== d || me !== d.sseq || input.value !== q) return;
      render(res);
    }
    function accept(i) {
      const it = d.items[i];
      if (!it) return;
      // Список нарисован для другой строки или каретки: from/to устарели — просим свежий.
      if (input.value !== d.shownQ || input.selectionStart !== d.shownSel) { cancelAsk(); closePop(); ask(); return; }
      const v = input.value;
      const a = toUnits(v, it.from), b = toUnits(v, it.to);
      input.value = v.slice(0, a) + it.insert + v.slice(b);
      const caret = a + it.insert.length;
      input.setSelectionRange(caret, caret);
      // Новая метка заводится только таким явным выбором.
      if (it.kind === "create") d.agreed.add(it.insert.trim());
      closePop();
      preview(d, PREVIEW_MS);
      ask();
    }
    function move(k) {
      if (!d.items.length) return;
      d.active = (d.active + k + d.items.length) % d.items.length;
      d.explicit = true;
      mark();
    }

    input.addEventListener("input", () => {
      cancelAsk();
      clearTimeout(d.st);
      d.st = setTimeout(ask, SUGGEST_MS);
      preview(d, PREVIEW_MS);
    });
    cmt.addEventListener("input", () => paintApply());
    const caretMoved = () => {
      if (input.value !== d.askQ || input.selectionStart === d.askSel) return;
      cancelAsk(); closePop(); d.st = setTimeout(ask, SUGGEST_MS);
    };
    input.addEventListener("keyup", caretMoved);
    input.addEventListener("click", caretMoved);
    pop.addEventListener("mousedown", (e) => e.preventDefault());
    pop.addEventListener("click", (e) => { const o = e.target.closest(".opt"); if (o) accept(Number(o.dataset.index)); });
    pop.addEventListener("mousemove", (e) => {
      const o = e.target.closest(".opt");
      if (o && Number(o.dataset.index) !== d.active) { d.active = Number(o.dataset.index); mark(); }
    });

    input.addEventListener("keydown", (e) => {
      if (e.isComposing) return;
      if (e.ctrlKey && !e.altKey && !e.metaKey && (e.code === "Space" || e.key === " ")) {
        e.preventDefault(); clearTimeout(d.st); ask(); return;
      }
      if (e.altKey || e.metaKey || e.ctrlKey) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!isOpen()) { ask(); return; }
        move(e.key === "ArrowDown" ? 1 : -1);
      } else if (e.key === "Tab" && !e.shiftKey && isOpen() && d.active >= 0) {
        e.preventDefault();
        accept(d.active);
      } else if (e.key === "Enter") {
        e.preventDefault(); // Enter не применяет: для этого Ctrl+Enter, чтобы не применить случайно
        if (isOpen() && d.explicit && d.active >= 0) accept(d.active); else closePop();
      } else if (e.key === "Escape" && isOpen()) {
        e.preventDefault(); e.stopPropagation();
        cancelAsk(); closePop(); // первый Esc закрывает список, второй — окно
      }
    });

    // Клавиши окна. Внутри окна — обработчик на корне; снаружи (фокус на body, щелчок по пустому месту)
    // их ловит document в фазе capture, иначе клавиши страницы (j/k, a, Delete, Ctrl+M…) дошли бы
    // до страницы под окном. Страницам ничего не уходит, пока окно открыто.
    const keys = (e) => {
      if (e.isComposing) return false;
      if (e.key === "Escape") { e.preventDefault(); close(); }
      else if (e.key === "Enter" && e.ctrlKey && !e.altKey && !e.metaKey) { e.preventDefault(); doApply(d); }
      else if (e.key === "Tab") trap(d, e);
      else if (e.ctrlKey && e.altKey && !e.metaKey && !e.shiftKey && !(e.getModifierState && e.getModifierState("AltGraph"))) {
        if (e.code === "KeyK") { e.preventDefault(); if (d.busy || !lsGet()) return true; input.value = lsGet(); input.setSelectionRange(input.value.length, input.value.length); preview(d, 0); }
        else if (e.code === "KeyJ") { e.preventDefault(); input.focus(); }
      }
      return true;
    };
    root.addEventListener("keydown", (e) => { if (keys(e)) e.stopPropagation(); });
    d.onKey = (e) => {
      if (d.box.contains(e.target) || e.target.closest("#ack-dialog")) return; // внутри окна или диалога DoR/DoD — как обычно
      if (keys(e)) e.stopImmediatePropagation(); // и capture-слушатели document (undo в app.js)
    };
    document.addEventListener("keydown", d.onKey, true);
  }

  function trap(d, e) {
    const f = [...d.box.querySelectorAll("input, textarea, button, a[href]")].filter((x) => !x.disabled && x.offsetParent !== null);
    if (!f.length) { e.preventDefault(); return; }
    const first = f[0], last = f[f.length - 1], a = document.activeElement;
    if (e.shiftKey && (a === first || !d.box.contains(a))) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && (a === last || !d.box.contains(a))) { e.preventDefault(); first.focus(); }
  }

  // ---------- вход: клавиши и кнопки ----------
  document.addEventListener("click", (e) => {
    const b = e.target.closest("[data-command-open]");
    if (b) { e.preventDefault(); open(""); }
  });
  document.addEventListener("keydown", (e) => {
    if (e.isComposing || e.defaultPrevented || !e.ctrlKey || !e.altKey || e.metaKey || e.shiftKey) return;
    // На раскладках, где Ctrl+Alt — это AltGr, сочетание набирает символ: не перехватываем.
    if (e.getModifierState && e.getModifierState("AltGraph")) return;
    if (e.code === "KeyJ") { e.preventDefault(); open(""); }
    else if (e.code === "KeyK") { e.preventDefault(); open(lsGet()); }
  });
})();
