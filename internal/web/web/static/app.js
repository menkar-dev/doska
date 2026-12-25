// taskboard: немного ванильного JS поверх серверных страниц.
// Всё меняется через REST /api, после чего #main перечитывается с сервера —
// своего состояния у страницы нет, поэтому и рассинхрона нет.
(function () {
  "use strict";
  const T = window.t, Tn = window.tn; // сообщения каталога (i18n.js); имя t в замыканиях занято задачей
  const ME = document.body.dataset.me || "";
  const main = document.getElementById("main");
  const toast = document.getElementById("toast");
  let dragging = null;

  function say(msg, bad) {
    toast.textContent = msg;
    toast.className = "show" + (bad ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, bad ? 6000 : 2500);
  }

  // Общие диалоги на <dialog>: подтверждение и ввод строки вместо нативных окон,
  // создание сущностей — openDialog. Esc и «Cancel» закрывают без действия.
  const askDlg = document.querySelector("[data-ask]");
  function openDialog(dlg, focusSel) {
    dlg.returnValue = "";
    if (!dlg.open) dlg.showModal();
    const f = dlg.querySelector(focusSel || "[autofocus], input:not([type=hidden]):not([disabled]), textarea, select");
    if (f) { f.focus(); if (f.select && f.tagName !== "SELECT") f.select(); }
  }
  // ask — null при отмене, иначе введённая строка (o.field) или true.
  function ask(text, o) {
    o = o || {};
    const d = askDlg, field = d.querySelector("[data-ask-field]"), inp = field.querySelector("input");
    d.querySelector("[data-ask-text]").textContent = text;
    field.hidden = !o.field;
    inp.value = o.value || "";
    inp.setAttribute("aria-label", text);
    d.querySelector("[data-ask-ok]").classList.toggle("danger", !!o.danger);
    d.querySelector("[data-dialog-close]").hidden = !!o.notice;
    d.dataset.askKind = o.field ? "prompt" : "confirm";
    return new Promise((resolve) => {
      d.addEventListener("close", () => resolve(d.returnValue === "ok" ? (o.field ? inp.value : true) : null), { once: true });
      openDialog(d, o.field ? "input" : "[data-ask-ok]");
    });
  }
  const yes = (text, o) => ask(text, o).then((v) => v !== null);
  const askText = (text, value, o) => ask(text, { ...o, field: true, value });
  document.addEventListener("click", (e) => {
    const c = e.target.closest("[data-dialog-close]");
    if (c) { e.preventDefault(); c.closest("dialog").close(); return; }
    const n = e.target.closest("[data-new]");
    if (n && creators[n.dataset.new]) { e.preventDefault(); creators[n.dataset.new](n); }
  });
  // creators — «+ New …» по месту: data-new="вид" открывает диалог этого вида.
  const creators = {};

  // formDialog — диалог создания: submit(form) шлёт запрос, ошибка остаётся внутри
  // (тост под модальным слоем не виден); промис — результат или null, если закрыли.
  function formDialog(dlg, o) {
    return new Promise((resolve) => {
      const f = dlg.querySelector("form"), err = dlg.querySelector("[data-dialog-err]");
      let result = null;
      const onSubmit = async (e) => {
        e.preventDefault();
        const btn = f.querySelector("button.primary");
        err.hidden = true;
        for (const el of f.elements) { // required без пробелов: браузер пустое из пробелов пропускает
          if (el.required && /^(text|search)$|^textarea$/.test(el.type) && !el.value.trim()) {
            err.textContent = T("js.app.required");
            err.hidden = false;
            el.focus();
            return;
          }
        }
        btn.disabled = true;
        try { result = await o.submit(f); dlg.close("ok"); } catch (x) { err.textContent = x.message; err.hidden = !x.message; }
        btn.disabled = false;
      };
      f.addEventListener("submit", onSubmit);
      const onCancel = (e) => { if (f.querySelector("button.primary").disabled) e.preventDefault(); }; // запрос идёт — Esc не закрывает
      dlg.addEventListener("cancel", onCancel);
      dlg.addEventListener("close", () => { f.removeEventListener("submit", onSubmit); dlg.removeEventListener("cancel", onCancel); resolve(result); }, { once: true });
      f.reset();
      err.hidden = true;
      if (o.prepare) o.prepare(f);
      openDialog(dlg, o.focus);
    });
  }

  // newSprint — общий диалог «New sprint»; o.name/title/ok меняют предзаполнение и надписи.
  async function nextSprintName() {
    const names = new Set(), all = await apiAll("/api/v1/sprints?closed=1");
    all.forEach((s) => names.add(s.name));
    let n = all.length + 1;
    while (names.has("Sprint " + n)) n++;
    return "Sprint " + n;
  }
  async function newSprint(o) {
    o = o || {};
    const d = document.getElementById("dlg-sprint");
    const next = o.name || await nextSprintName().catch(() => "");
    return formDialog(d, {
      focus: "input[name=name]",
      prepare(f) {
        f.elements.name.value = next;
        f.elements.goal.value = o.goal || "";
        f.elements.capacity.value = o.capacity || "";
        const t = d.querySelector("[data-dlg-title]"), ok = d.querySelector("[data-dlg-ok]");
        t.textContent = o.title || t.dataset.default;
        ok.textContent = o.ok || ok.dataset.default;
      },
      submit(f) {
        const b = {};
        new FormData(f).forEach((v, k) => { b[k] = String(v).trim(); });
        b.capacity = b.capacity === "" ? 0 : Number(b.capacity);
        return o.collect ? b : api("POST", "/api/v1/sprints", b);
      },
    }).then((r) => (r && !o.collect ? adoptedNote(r).then(() => r) : r));
  }
  // adoptedNote — что новый спринт взял из отмеченных «следующий»; окном, а не тостом: ключи надо успеть прочесть.
  async function adoptedNote(r) {
    const keys = (l) => l.map((x) => x.key || "#" + x.id).join(", ");
    const lines = [["adopted", "js.app.next_adopted"], ["adopted_skipped", "js.app.next_skipped"]]
      .filter(([k]) => r && r[k] && r[k].length).map(([k, m]) => Tn(m, r[k].length, keys(r[k]), r.adopted_into));
    if (lines.length) await ask(lines.join("\n\n"), { notice: true });
  }
  // newIssue — единственный экран создания задачи. btn.dataset — откуда позвали, всё можно поменять в форме:
  // project, type, assignee, status, inSprint (номер спринта, next или пусто), parent + parentLabel + parentType,
  // linkTo + linkType + linkLabel (связь новой задачи с этой), summary, title (заголовок окна).
  const issueDlg = document.getElementById("dlg-issue");
  const issueForm = () => issueDlg.querySelector("form");
  let wantState = "";
  // syncStates — статусы, в которых процесс проекта пускает завести задачу: в спринте и вне его они разные.
  function syncStates() {
    const f = issueForm(), sel = f.elements.status;
    const p = f.elements.project.selectedOptions[0], sp = f.elements.sprint.selectedOptions[0];
    const by = p && JSON.parse(f.dataset.states || "{}")[p.value];
    const list = by ? by[sp && sp.hasAttribute("data-enters") ? "sprint" : "backlog"] : [];
    sel.textContent = "";
    list.forEach((x, i) => {
      if (i && !x.initial && !p.hasAttribute("data-moves")) return;
      const o = new Option(x.label, x.key, i === 0, x.key === wantState || i === 0);
      o.dataset.how = i === 0 ? "own" : x.initial ? "initial" : "move";
      sel.add(o);
    });
    sel.closest("label").hidden = !sel.options.length;
  }
  // syncParent — у эпика родителя нет, подзадача не лежит в эпике (то же проверяет сервер).
  function syncParent() {
    const f = issueForm(), type = f.elements.type, has = !!f.elements.parent.value, epic = has && f.dataset.parentType === "epic";
    for (const o of type.options) o.disabled = (has && o.value === "epic") || (epic && o.value === "subtask");
    if (!type.selectedOptions[0] || type.selectedOptions[0].disabled) type.value = epic ? "task" : "subtask";
    issueDlg.querySelector(".f-parent").hidden = type.value === "epic";
    issueDlg.querySelector("[data-create-parent-clear]").hidden = !has;
  }
  function setParent(id, label, type) {
    const f = issueForm(), b = issueDlg.querySelector("[data-create-parent]");
    f.elements.parent.value = id;
    f.dataset.parentType = type || "";
    b.textContent = id ? label || "#" + id : b.dataset.none;
    syncParent();
  }
  function pickParent(btn) {
    const f = issueForm(), found = new Map();
    openPicker(btn, {
      listLabel: T("js.app.link_issues"),
      placeholder: T("js.app.link_search"),
      inputLabel: T("js.app.parent_pick"),
      delay: 200,
      async load(q) {
        const p = new URLSearchParams({ limit: "20" }), q1 = q.replace(/^#/, "");
        if (q1) p.set("q", q1);
        else {
          p.set("type", "epic");
          if (f.elements.project.value) p.set("project", f.elements.project.value);
        }
        try {
          const r = await api("GET", "/api/v1/issues?" + p);
          const items = (r.items || []).filter((t) => t.type !== "subtask" && !(t.type === "epic" && f.elements.type.value === "subtask")).slice(0, 8);
          items.forEach((t) => found.set(String(t.id), t));
          return { groups: [{ title: "", items: items.map((t) => ({ value: String(t.id), name: (t.key || "#" + t.id) + " " + t.title })) }], empty: T(q1 ? "js.app.link_none" : "js.app.link_type") };
        } catch (x) { return { groups: [], empty: x.message }; }
      },
      choose(o) {
        const t = found.get(o.dataset.value);
        if (t.type !== "epic" && f.elements.type.value === "task") f.elements.type.value = "subtask";
        setParent(o.dataset.value, o.firstChild.textContent, t.type);
      },
    });
  }
  issueDlg.addEventListener("change", (e) => {
    if (e.target.name === "status") wantState = e.target.value;
    if (e.target.name === "project" || e.target.name === "sprint") syncStates();
    if (e.target.name === "type") {
      if (e.target.value === "epic") setParent("");
      else syncParent();
    }
  });
  issueDlg.addEventListener("click", (e) => {
    const pick = e.target.closest("[data-create-parent]");
    if (pick) {
      if (combo && combo.btn === pick) closeCombo(true);
      else pickParent(pick);
    } else if (e.target.closest("[data-create-parent-clear]")) {
      setParent("");
      issueDlg.querySelector("[data-create-parent]").focus();
    } else if (e.target.closest("[data-create-me]")) {
      const a = issueForm().elements.assignee;
      a.value = ME;
      a.focus();
    }
  });
  issueDlg.addEventListener("scroll", () => closeCombo(false), { passive: true });
  issueDlg.addEventListener("close", () => closeCombo(false));

  // createIssue — запись из формы. Перевод в выбранный статус и связь идут следом за созданием; их отказ задачу не
  // отменяет и форму не держит (повтор завёл бы вторую), а попадает в notes.
  async function createIssue(f, linkTo) {
    const data = formJSON(f), st = f.elements.status.selectedOptions[0], link = data.link_type;
    delete data.link_type;
    if (!st || st.dataset.how !== "initial") delete data.status;
    if (data.parent === "") delete data.parent; else data.parent = Number(data.parent);
    for (const k of ["estimate", "value", "assignee", "due", "description"]) if (!data[k]) delete data[k];
    const t = await withLabels((b) => ack((x) => api("POST", "/api/v1/issues", { ...b, ...x })), data);
    t.notes = [];
    if (st && st.dataset.how === "move" && st.value !== t.status) {
      try { Object.assign(t, await ack((x) => api("PATCH", "/api/v1/issues/" + t.id, { status: st.value, ...x }))); }
      catch (e) { t.notes.push(T("js.app.created_not_moved", st.label, e.message)); }
    }
    if (link && linkTo) {
      try { await api("POST", "/api/v1/issues/" + t.id + "/links", { type: link, to: linkTo }); }
      catch (e) { t.notes.push(T("js.app.created_not_linked", linkTo, e.message)); }
    }
    return t;
  }

  // from — где стоял фокус, если вызвали не кнопкой: туда он и вернётся.
  async function newIssue(btn, from) {
    const o = (btn && btn.dataset) || {}, d = issueDlg;
    if (d.open) return;
    const page = main.querySelector("article.yt-issue");
    from = from || (btn && btn.tagName ? btn : document.activeElement);
    const back = from && from !== document.body ? selectorsOf(from) : [];
    const choose = (sel, v) => { if (v !== undefined && [...sel.options].some((x) => x.value === v)) sel.value = v; };
    const t = await formDialog(d, {
      focus: "input[name=title]",
      prepare(f) {
        choose(f.elements.project, o.project !== undefined ? o.project : page ? page.dataset.project : undefined);
        f.elements.title.value = o.summary || "";
        f.elements.type.value = o.type || "task";
        f.elements.assignee.value = o.assignee || "";
        const sp = o.inSprint && [...f.elements.sprint.options].find((x) => x.value === o.inSprint || x.dataset.id === o.inSprint);
        if (sp) sp.selected = true;
        setParent(o.parent && o.parent !== "0" ? o.parent : "", o.parentLabel, o.parentType);
        wantState = o.status || "";
        syncStates();
        d.querySelector(".f-link").hidden = !o.linkTo;
        f.elements.link_type.value = o.linkTo ? o.linkType || "relates_to" : "";
        d.querySelector("[data-create-link-to]").textContent = o.linkLabel || o.linkTo || "";
        const h = d.querySelector("[data-dlg-title]");
        h.textContent = o.title || h.dataset.default;
      },
      submit: (f) => createIssue(f, o.linkTo),
    });
    if (t) {
      const add = o.linkTo && from.closest("details.yt-add");
      if (add) { // раскрытая форма связи после перечитывания снова открыла бы выбор задачи
        add.open = false;
        back.unshift("details.yt-add:has(form[data-form=link]) > summary");
      }
      // Страницы настроек держат несохранённое: их не перечитываем.
      if (!main.querySelector("[data-settings]")) await refresh();
      if (o.type === "subtask" && !t.notes.length) say(T("js.app.subtask_created")); else announceCreated(t);
    }
    if (!document.activeElement || document.activeElement === document.body) {
      const el = back.map((q) => document.querySelector(q)).find(Boolean);
      if (el) el.focus({ preventScroll: true });
    }
    return t;
  }
  creators.issue = newIssue;
  // newRelease — диалог «New release»; project — проект по умолчанию (иначе из адреса).
  async function newRelease(project) {
    const d = document.getElementById("dlg-release");
    return formDialog(d, {
      focus: "input[name=name]",
      prepare(f) {
        const p = project || new URLSearchParams(location.search).get("project");
        if (p && f.elements.project.querySelector('[value="' + CSS.escape(p) + '"]')) f.elements.project.value = p;
      },
      submit(f) {
        const b = {};
        new FormData(f).forEach((x, k) => { b[k] = String(x).trim(); });
        const key = b.project;
        delete b.project;
        return api("POST", "/api/v1/projects/" + encodeURIComponent(key) + "/versions", b);
      },
    });
  }
  creators.release = async (btn) => {
    if (!await newRelease(btn && btn.dataset ? btn.dataset.project : "")) return;
    say(T("js.app.release_created"));
    refresh();
  };
  // keyedDialog — диалог создания с полем «ключ», выводимым из имени, пока его не правили руками.
  const slug = (v, sep) => v.toLowerCase().replace(/[^a-z0-9._-]+/g, sep).replace(/^[^a-z0-9]+|[-_]+$/g, "");
  const keyedDialog = (id, o) => formDialog(document.getElementById(id), {
    focus: "input[name=" + (o.focus || "name") + "]",
    prepare(f) {
      const key = f.querySelector("[data-key-from]");
      if (key) {
        key.dataset.touched = "";
        key.oninput = () => { key.dataset.touched = "1"; };
        f.elements[key.dataset.keyFrom].oninput = (e) => { if (!key.dataset.touched) key.value = slug(e.target.value, "-"); };
      }
      if (o.prepare) o.prepare(f);
    },
    submit: (f) => {
      const d = {};
      new FormData(f).forEach((v, k) => { d[k] = String(v).trim(); });
      return o.submit(d);
    },
  });
  const newProject = () => keyedDialog("dlg-project", { submit: (d) => { d.workflow_id = Number(d.workflow_id); return api("POST", "/api/v1/projects", d); } });
  // Фильтр сохраняется с того места, где его набрали; без перехода на /search.
  creators.filter = async (btn) => {
    const q = main.querySelector("input[name=jql]");
    const jql = btn.dataset.jql !== undefined ? btn.dataset.jql : q ? q.value.trim() : "";
    const d = document.getElementById("dlg-filter");
    const x = await formDialog(d, {
      focus: "input[name=name]",
      prepare(f) { f.elements.jql.value = jql; },
      async submit(f) {
        // Ошибка запроса — рядом с полем, с вариантами; пустое сообщение прячет общий блок отказа.
        if (!await TBJql.checkField(f.elements.jql, () => f.requestSubmit())) throw new Error("");
        const b = {};
        new FormData(f).forEach((v, k) => { b[k] = String(v).trim(); });
        return api("POST", "/api/v1/filters", b);
      },
    });
    if (x) { say(T("js.app.filter_saved")); refresh(); }
  };
  creators.sprint = async (btn) => {
    const sp = await newSprint();
    if (!sp) return;
    if (btn && btn.dataset.task) {
      await ack((x) => api("PATCH", "/api/v1/issues/" + btn.dataset.task, { sprint: String(sp.id), ...x })).catch((e) => { if (!e.cancelled) say(e.message, true); });
      refresh();
      return;
    }
    if (document.querySelector("[data-plan]")) { location.href = "/sprints/plan?sprint=" + sp.id; return; }
    say(T("js.app.sprint_planned"));
    refresh();
  };

  async function api(method, url, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    const r = await TBErr.fetch(url, opt);
    if (method !== "GET") writes++;
    if (r.status === 401) throw TBErr.signedOut(); // cookie истекла или токен сменили: страница остаётся
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(TBErr.text(r, data));
      err.status = r.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  // apiAll — все страницы коллекции v1 одним списком: идёт по next_cursor, пока есть has_more.
  async function apiAll(url) {
    const items = [];
    let cursor = "";
    for (;;) {
      const page = await api("GET", url + (url.includes("?") ? "&" : "?") + "limit=500" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
      items.push(...(page.items || []));
      if (!page.has_more || !page.next_cursor) return items;
      cursor = page.next_cursor;
    }
  }

  // hooks — { save(): state, restore(state) } страниц со своим состоянием
  // поверх серверной разметки (issue.js); refresh зовёт их вокруг подмены #main.
  const hooks = [];

  // closeSprintEdit — заголовок спринта из режима правки обратно в просмотр.
  function closeSprintEdit(det, quiet) {
    if (!det) return;
    det.open = false;
    resetEdit(det.querySelector("form"));
    const pen = det.closest("article.sprint").querySelector("button[data-sprint-edit-open]");
    if (pen) {
      pen.setAttribute("aria-expanded", "false");
      if (!quiet) pen.focus();
    }
  }
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    const det = e.target.closest && e.target.closest(".sprint header details.rel-edit[open]");
    if (det) { e.preventDefault(); closeSprintEdit(det); }
  });

  // writes — сколько своих записей (не GET) завершилось. Снимок страницы, за время
  // загрузки которого прошла запись, мог быть отрисован до неё и вернул бы прежний
  // updated_at задачи (ложный 409 на следующей правке): такой перечитываем заново.
  let writes = 0;

  // Автообновление ждёт, пока человек занят (typing), но не вечно: через IDLE_MS без щелчков и клавиш
  // страница обновляется вокруг открытого. owed — обновление отложено, его ждут сразу после закрытия.
  const IDLE_MS = 5 * 60 * 1000;
  let owed = false, lastInput = Date.now();
  for (const ev of ["pointerdown", "keydown", "input", "wheel"]) document.addEventListener(ev, () => { lastInput = Date.now(); }, { capture: true, passive: true });
  const quiet = (ms) => Date.now() - lastInput >= ms;
  const inDrag = () => dragging || main.querySelector(".dragging");
  const selectOpen = () => { try { return !!main.querySelector("select:open"); } catch (_) { return false; } }; // :open знают не все браузеры
  // Отмеченные строки и редактор процесса подмена стёрла бы: их ждём без срока, под пометкой «не обновляется».
  const pinned = () => main.querySelector("[data-settings], input.pick:checked, .jql-err.pinned:not([hidden])");
  const held = () => inDrag() || (typing() && (pinned() || !quiet(IDLE_MS)));

  // openPlace — открытый выбор поля или правка пункта списка и селектор того же места в свежей разметке.
  function openPlace() {
    const pop = main.querySelector(".yt-fields .fr > .yt-pop");
    if (pop) return [pop.parentElement, '.yt-fields .fr[data-field="' + pop.parentElement.dataset.field + '"]'];
    const at = main.querySelector(".cl-edit-in:focus"), li = at && at.closest("li[data-cl-id]");
    return li ? [li, 'li[data-cl-id="' + CSS.escape(li.dataset.clId) + '"]'] : null;
  }
  // swapMain подменяет содержимое #main. Открытое место и его предки остаются теми же узлами, меняется всё
  // вокруг: выбор не закрывается и не теряет фокус. Версия задачи (data-updated на предке) остаётся прежней,
  // поэтому чужую правку этого поля выбор не затрёт молча. Места в свежей странице нет — подмена целиком.
  function swapMain(fresh) {
    const place = openPlace();
    const pairs = [];
    let a = place && place[0], b = place && fresh.querySelector(place[1]);
    for (; a && b && a !== main && b !== fresh && a.tagName === b.tagName; a = a.parentElement, b = b.parentElement) pairs.push([a, b]);
    if (!place || a !== main || b !== fresh) { main.innerHTML = fresh.innerHTML; return; }
    for (const [cur, next] of pairs) {
      while (cur.previousSibling) cur.previousSibling.remove();
      while (cur.nextSibling) cur.nextSibling.remove();
      while (next.previousSibling) cur.parentNode.insertBefore(next.parentNode.firstChild, cur);
      while (next.nextSibling) cur.parentNode.append(next.nextSibling);
    }
    owed = true; // само открытое место осталось прежним
  }

  // refresh перечитывает текущую страницу и подменяет #main. auto — не по действию человека: если он за время
  // запроса что-то открыл или начал набирать, ответ выбрасываем и перечитаем, когда закончит.
  async function refresh(auto) {
    let r, html;
    for (;;) {
      const seen = writes;
      try { r = await TBErr.fetch(location.href, { cache: "no-store" }); } catch (e) { return; }
      if (r.redirected && new URL(r.url).pathname === "/login") { TBErr.signedOut(); return; }
      // 400 — обычная страница с неразобранным запросом. Остальные отказы страницу не подменяют.
      if (!r.ok && r.status !== 400) { TBErr.banner("stale", T("js.app.err_stale") + " " + TBErr.text(r)); return; }
      TBErr.hide("stale");
      html = await r.text();
      if (seen === writes) break;
    }
    const doc = new DOMParser().parseFromString(html, "text/html");
    const fresh = doc.getElementById("main");
    if (!fresh) return;
    if (auto === true ? held() : inDrag() || (selectOpen() && !quiet(IDLE_MS))) { owed = true; return; }
    owed = false;
    stale(false);
    const open = [...main.querySelectorAll("details[open]")].map(detailsKey);
    const typed = dirtyFields();
    const notes = [...main.querySelectorAll("form > .conflict")].map((p) => [formKey(p.parentElement), p]);
    const sets = seenSets();
    const board = main.querySelector(".board");
    const left = board ? board.scrollLeft : 0, top = board ? board.scrollTop : 0;
    // Страница может держать то, что живёт поверх отрисованного сервером
    // (правка на месте на странице задачи): снять до подмены, вернуть после.
    const kept = hooks.map((h) => h.save());
    const focus = document.activeElement, at = focusedField(focus);
    swapMain(fresh);
    snapshot(main);
    hooks.forEach((h, i) => h.restore(kept[i]));
    // Доска — свой контейнер прокрутки (вбок и вниз): без этого обновление
    // возвращало её к первой колонке и первой карточке.
    const nb = (left || top) && main.querySelector(".board");
    if (nb) { nb.scrollLeft = left; nb.scrollTop = top; }
    for (const d of main.querySelectorAll("details")) if (open.includes(detailsKey(d))) d.open = true;
    restoreFields(typed);
    for (const [key, p] of notes) {
      const f = formBy(key);
      if (f && [...f.elements].some(isDirty)) showNote(f, p);
    }
    noteSets(sets);
    if (focus.isConnected && focus !== document.body) focus.focus({ preventScroll: true });
    else if (at && document.activeElement === document.body) refocusField(at);
    document.title = doc.title;
    // Списки диалога новой задачи — спринты, метки, люди — тоже могли измениться.
    const made = doc.getElementById("dlg-issue");
    if (made && !issueDlg.open) issueDlg.innerHTML = made.innerHTML;
    // Шапка: значок непрочитанных входящих мог измениться.
    const nav = document.querySelector("header.top nav"), freshNav = doc.querySelector("header.top nav");
    if (nav && freshNav) nav.innerHTML = freshNav.innerHTML;
  }

  // detailsKey — раскрывашка по месту: класс плюс ближайший владелец
  // (спринт, запись, задача, релиз). Одинаковых «Изменить» на странице много.
  function detailsKey(d) {
    const own = d.parentElement && d.parentElement.closest("[data-sprint], [data-entry], [data-id], [data-version], [data-task]");
    const id = own ? [...own.attributes].filter((a) => a.name.startsWith("data-")).map((a) => a.name + "=" + a.value).join("&") : "";
    return d.className + "|" + id;
  }

  // fieldValue — значение поля одной строкой: для сравнения с отрисованным.
  function fieldValue(el) {
    if (el.type === "checkbox" || el.type === "radio") return el.checked ? "1" : "0";
    if (el.tagName === "SELECT" && el.multiple) return [...el.options].filter((o) => o.selected).map((o) => o.value).join(",");
    return el.value;
  }
  // snapshot — запомнить в data-init значения полей, как их отрисовал сервер.
  // «Изменено» — только отличие от этого снимка: ни пустой скрытый список, ни
  // textarea без placeholder, ни поле JQL с запросом не держат автообновление.
  const fieldSel = "input, textarea, select";
  function snapshot(root) {
    for (const el of root.querySelectorAll(fieldSel)) el.dataset.init = fieldValue(el);
  }
  snapshot(main);
  // saveOnChange — списки, которые сохраняют выбор сразу: они не бывают «изменены».
  const saveOnChange = "select[data-status-of], select[data-priority-of], select[data-sprint-of], select[data-filter-pick]";
  function isDirty(el) {
    if (el.matches(saveOnChange) || el.type === "hidden" || el.matches("input.pick") || (el.form && el.form.matches("form[data-autosubmit]") && !el.matches("[data-jql-suggest]"))) return false;
    return el.dataset.init !== undefined && fieldValue(el) !== el.dataset.init;
  }

  // formKey — форма по её атрибутам, где бы ни стояла; открытая правка комментария — та же форма, что скрытая.
  function formKey(form) {
    const c = form.cloneNode(false);
    c.hidden = false;
    return c.outerHTML;
  }
  const formBy = (key) => [...main.querySelectorAll("form")].find((x) => formKey(x) === key);
  function commentEditing(form, on) {
    form.hidden = !on;
    form.closest("li.entry").querySelector(".entry-text").hidden = on;
  }

  // seenValue — значение, которое человек видел, когда начал править поле: перечитывание страницы его не меняет.
  const seenValue = (el) => (el.dataset.seen !== undefined ? el.dataset.seen : el.defaultValue);
  // editedForm — тело правки: только изменённые поля и что на их месте видел человек (if_seen). Чужую правку
  // другого поля такая запись не трогает, а этого — получает 409.
  function editedForm(form) {
    const d = {}, seen = {};
    for (const el of form.elements) {
      if (!el.name || !isDirty(el)) continue;
      d[el.name] = el.value.trim();
      seen[el.name] = seenValue(el);
    }
    if (Object.keys(d).length) d.if_seen = seen;
    return d;
  }
  // Набор галочек (состав группы, матрица прав): перечитывание подставляет чужой набор под своё набранное, и форма
  // меняется под рукой — рядом пишем, что именно. note.seen — набор до первой такой подмены.
  const setBox = "input[data-member], input[data-grant]";
  function boxStates(form) {
    const label = (c) => c.getAttribute("aria-label") || c.closest("label").textContent.replace(/\s+/g, " ").trim();
    return new Map([...form.querySelectorAll(setBox)].map((c) => [c.name, { on: c.checked, mine: isDirty(c), label: label(c) }]));
  }
  function seenSets() {
    return [...main.querySelectorAll("form")].filter((f) => f.querySelector(setBox) && [...f.elements].some(isDirty)).map((f) => {
      const note = f.querySelector(":scope > .conflict");
      return [formKey(f), (note && note.seen) || boxStates(f)];
    });
  }
  function noteSets(sets) {
    for (const [key, seen] of sets) {
      const f = formBy(key);
      if (!f || ![...f.elements].some(isDirty)) continue;
      const now = boxStates(f), on = [], off = [];
      for (const [name, b] of now) if (!b.mine && b.on !== !!(seen.get(name) || {}).on) (b.on ? on : off).push(b.label);
      for (const [name, b] of seen) if (b.on && !now.has(name)) off.push(b.label);
      const diff = [off.length && T("js.app.seen_off", off.join(", ")), on.length && T("js.app.seen_on", on.join(", "))].filter(Boolean).join("; ");
      const note = f.querySelector(":scope > .conflict");
      if (note && note.diff === diff) continue;
      if (diff) showNote(f, Object.assign(conflictNote(T("js.app.conflict_changes", diff)), { seen, diff }));
      else if (note && note.diff) note.remove();
    }
  }
  function conflictNote(text) {
    const p = document.createElement("p");
    p.className = "conflict";
    p.setAttribute("role", "alert");
    p.textContent = text;
    return p;
  }

  // resetEdit — отбросить набранное: значения с сервера, без пометок о чужой правке.
  function resetEdit(form) {
    form.reset();
    for (const el of form.elements) delete el.dataset.seen;
    for (const p of form.querySelectorAll(":scope > .conflict")) p.remove();
  }
  function showNote(form, p) {
    for (const old of form.querySelectorAll(":scope > .conflict")) old.remove();
    form.append(p);
    if (form.dataset.form === "comment-edit") form.closest("li.entry").querySelector(".entry-text").hidden = false;
  }
  // conflictText — что сохранили другие в полях, которые правит человек; пусто — его значение совпало с чужим.
  function conflictText(form) {
    const out = [];
    for (const el of form.elements) {
      if (!el.name || !isDirty(el) || el.dataset.seen === undefined || el.dataset.seen === el.defaultValue) continue;
      const label = el.getAttribute("aria-label") || (el.closest("label") || el).textContent.trim();
      const v = el.defaultValue.trim();
      out.push(T("js.app.conflict_field", label, v.length > 120 ? v.slice(0, 119) + "…" : v || "—"));
    }
    if (!out.length) return "";
    const cancel = form.querySelector("[data-sprint-edit-cancel], [data-version-edit-cancel], [data-comment-cancel]");
    return out.join(" ") + " " + T(cancel ? "js.app.conflict_cancel" : "js.app.conflict_again");
  }
  // keepTyped — отправить правку формы (send(form)). Поле тем временем изменили: страница перечитывается вокруг
  // набранного, рядом — что сохранили другие; повторное сохранение осознанно перезапишет.
  async function keepTyped(send, form) {
    const key = formKey(form);
    for (let again = false; ; again = true) {
      const f = formBy(key) || form;
      try {
        const res = await send(f);
        if (f !== form) resetEdit(f);
        return res;
      } catch (e) {
        if (!e.data || e.data.code !== "err.conflict.seen") throw e;
        await refresh().catch(() => {});
        const now = formBy(key);
        // Набор (состав, права): страница перечитана, своё легло поверх чужого — повторная запись чужого не отменит.
        const text = now && (e.data.changes
          ? (now !== f && [...now.elements].some(isDirty) ? T("js.app.conflict_changes", e.data.changes.join("; ")) : "")
          : conflictText(now));
        if (now) for (const el of now.elements) if (now !== f) delete el.dataset.seen;
        if (!text) { if (again || !now || now === f) throw e; continue; }
        e.message = text;
        const { seen, diff } = now.querySelector(":scope > .conflict") || {};
        showNote(now, Object.assign(conflictNote(text), { seen, diff }));
        throw e;
      }
    }
  }

  // dirtyFields — поля форм с несохранённым вводом (значение не то, что отрисовал
  // сервер). Перечитывание страницы их не трогает: иначе набранное имя нового спринта
  // молча пропадало, и спринт заводился «Спринтом N».
  function dirtyFields() {
    const out = [];
    for (const el of main.querySelectorAll(fieldSel)) {
      if (!el.name || !el.form || !isDirty(el)) continue;
      out.push({ form: formKey(el.form), name: el.name, value: el.value, checked: el.checked, seen: seenValue(el) });
    }
    return out;
  }
  // selectChanged — список выбран не так, как отрисовал сервер. Без атрибута selected
  // браузер выбирает первый пункт, а defaultSelected у него false: сравнивать по
  // пунктам нельзя, иначе такой список «изменён» с загрузки и автообновление не идёт
  // никогда.
  function selectChanged(el) {
    if (el.multiple) return [...el.options].some((o) => o.selected !== o.defaultSelected);
    const def = [...el.options].findIndex((o) => o.defaultSelected);
    return el.selectedIndex !== (def < 0 ? 0 : def);
  }
  // focusedField, refocusField — текстовое поле формы, где стоял курсор: подмена заменила его новым узлом.
  function focusedField(el) {
    if (!main.contains(el) || !el.name || !el.form || !el.matches("textarea, input[type=text], input:not([type])")) return null;
    return { form: formKey(el.form), name: el.name, sel: [el.selectionStart, el.selectionEnd] };
  }
  function refocusField(f) {
    const form = formBy(f.form);
    const el = form && form.elements[f.name];
    if (!el || !el.setSelectionRange) return;
    el.focus({ preventScroll: true });
    el.setSelectionRange(f.sel[0], f.sel[1]);
  }
  function restoreFields(list) {
    for (const f of list) {
      const form = formBy(f.form);
      const el = form && form.elements[f.name];
      if (!el || el instanceof RadioNodeList) continue;
      if (el.type === "checkbox" || el.type === "radio") el.checked = f.checked;
      else el.value = f.value;
      el.dataset.seen = f.seen;
      if (form.dataset.form === "comment-edit") commentEditing(form, true);
      const d = el.closest("details");
      if (d) d.open = true;
    }
  }

  // withLabels — запись с метками: если среди них есть незаведённые, сервер
  // отвечает 400 с unknown_labels; спрашиваем и повторяем с create_labels.
  function withLabels(send, body) {
    return send(body).catch(async (e) => {
      const miss = e.data && e.data.unknown_labels;
      if (!miss || !miss.length) throw e;
      if (!await yes(T("js.app.new_labels", miss.join(", ")))) throw e;
      return send(Object.assign({}, body, { create_labels: true }));
    });
  }

  // handleOf — ключ задачи из разметки страницы; без неё — «#номер».
  function handleOf(id) {
    const n = document.querySelector('[data-id="' + id + '"][data-handle]');
    return n ? n.dataset.handle : "#" + id;
  }

  // unmetOf — предупреждения режима warn из 409: у одной задачи — unmet, у пакета — failures[].unmet
  // ([{field, label, items}]). Конфликт версий или жёсткий отказ в пакете — не предупреждение:
  // null, ошибка остаётся прежней.
  function unmetOf(e) {
    const d = e.status === 409 && e.data;
    if (!d) return null;
    const rows = [];
    const add = (who, list) => list.forEach((u) => rows.push({ who, label: u.label, items: u.items }));
    if (Array.isArray(d.unmet) && d.unmet.length) add("", d.unmet);
    const fails = d.failures || [];
    if (fails.some((f) => !(f.unmet && f.unmet.length))) return null;
    for (const f of fails) add(handleOf(f.id), f.unmet);
    return rows.length ? rows : null;
  }

  // confirmUnmet — диалог «N пунктов не отмечено — всё равно перевести?». Esc и «Cancel» — отказ.
  function confirmUnmet(rows) {
    return new Promise((resolve) => {
      const prev = document.activeElement;
      const n = rows.reduce((a, r) => a + r.items.length, 0);
      const mk = (tag, cls, text) => { const x = document.createElement(tag); if (cls) x.className = cls; if (text != null) x.textContent = text; return x; };
      const wrap = mk("dialog"), box = mk("div", "box"), title = mk("h3", "", Tn("js.app.ack_title", n));
      wrap.id = "ack-dialog";
      wrap.setAttribute("role", "dialog");
      wrap.setAttribute("aria-modal", "true");
      wrap.setAttribute("aria-labelledby", "ack-title");
      title.id = "ack-title";
      box.append(title);
      for (const r of rows) {
        const head = (r.who ? r.who + " · " : "") + r.label;
        if (head) box.append(mk("p", "ack-head", head));
        const ul = mk("ul", "ack-items");
        r.items.forEach((x) => ul.append(mk("li", "", x)));
        box.append(ul);
      }
      const acts = mk("div", "ack-acts");
      const no = mk("button", "", T("js.app.ack_cancel")), yes = mk("button", "primary", T("js.app.ack_go"));
      no.type = yes.type = "button";
      no.dataset.ackNo = "";
      yes.dataset.ackYes = "";
      acts.append(no, yes);
      box.append(acts);
      wrap.append(box);
      const close = (v) => {
        document.removeEventListener("keydown", onKey, true);
        wrap.remove();
        if (prev && prev.isConnected) prev.focus();
        resolve(v);
      };
      const onKey = (e) => {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(false); }
        else if (e.key === "Tab") { // фокус остаётся в диалоге
          e.preventDefault();
          (document.activeElement === no ? yes : no).focus();
        }
        else if (e.key !== "Enter" && e.key !== " ") e.stopPropagation(); // клавиши страницы под диалогом молчат
      };
      document.addEventListener("keydown", onKey, true);
      no.addEventListener("click", () => close(false));
      yes.addEventListener("click", () => close(true));
      wrap.addEventListener("mousedown", (e) => { if (e.target === wrap) close(false); });
      document.body.append(wrap);
      wrap.showModal(); // в top layer: поверх открытого модального диалога создания
      no.focus();
    });
  }

  // ack — send(extra) шлёт запрос; на 409 с предупреждениями режима warn спрашивает
  // и повторяет с ack_warnings. Отказ человека — ошибка с cancelled: run её не показывает.
  async function ack(send) {
    try {
      return await send({});
    } catch (e) {
      const rows = unmetOf(e);
      if (!rows) throw e;
      if (!(await confirmUnmet(rows))) {
        const c = new Error(T("js.app.ack_cancelled"));
        c.cancelled = true;
        throw c;
      }
      return send({ ack_warnings: true });
    }
  }

  // trigger — кнопка или селект, с которых начато действие: пока запрос идёт,
  // они недоступны и показывают индикатор (второй клик не шлёт запрос дважды).
  // Запоминается на время обработки события, run забирает его синхронно.
  let trigger = null;
  function remember(el) { trigger = el; setTimeout(() => { if (trigger === el) trigger = null; }); }
  document.addEventListener("submit", (e) => {
    remember(e.submitter || e.target.querySelector("button:not([type=button])"));
  }, true);
  document.addEventListener("click", (e) => {
    const b = e.target.closest && e.target.closest("button");
    if (b && !(b.type === "submit" && b.form)) remember(b); // кнопку формы запомнит submit
  }, true);
  document.addEventListener("change", (e) => {
    if (e.target.matches && e.target.matches("select[data-status-of], select[data-sprint-of], select[data-priority-of]")) remember(e.target);
  }, true);
  // selectorsOf — как найти тот же элемент после refresh(): #main подменяется
  // целиком, и прежний узел уже не в документе. Сначала по всем data-атрибутам
  // и name, затем только по первому (у переключателей вроде «Следить» второй
  // атрибут — состояние, и он меняется); кнопку формы — через форму.
  function selectorsOf(el) {
    const tag = el.tagName.toLowerCase();
    const attrs = [...el.attributes].filter((a) => a.name.startsWith("data-") || a.name === "name")
      .map((a) => "[" + a.name + '="' + CSS.escape(a.value) + '"]');
    if (attrs.length) return [tag + attrs.join(""), tag + attrs[0]];
    if (el.form) return selectorsOf(el.form).map((f) => f + " " + tag + ":not([type=button])");
    return [];
  }
  // busy выключает элемент на время запроса; возвращает функцию, которая включает
  // его обратно и возвращает фокус, если он был на нём (или на его копии после refresh).
  function busy(el) {
    if (!el || el.disabled) return () => {};
    const focused = document.activeElement === el;
    const sels = focused ? selectorsOf(el) : [];
    el.disabled = true; // disabled снимает фокус — вернём его в конце
    el.setAttribute("aria-busy", "true");
    return () => {
      el.disabled = false;
      el.removeAttribute("aria-busy");
      if (!focused) return;
      // Человек за время запроса ушёл в другое поле — фокус не отнимаем.
      const now = document.activeElement;
      if (now && now !== document.body && now !== el && now.isConnected) return;
      let t = el.isConnected ? el : null;
      for (const q of sels) { if (t) break; t = document.querySelector(q); }
      if (t && !t.disabled && document.activeElement !== t) t.focus({ preventScroll: true });
    };
  }

  // Липкие панели (массовая правка, колонка задачи) встают под шапку; шапка
  // переносит меню на второй ряд на средней ширине, поэтому её высоту меряем.
  const head = document.querySelector("header.top");
  if (head && window.ResizeObserver) {
    new ResizeObserver(() => {
      const sticky = getComputedStyle(head).position === "sticky";
      document.documentElement.style.setProperty("--top-offset", (sticky ? head.offsetHeight : 0) + "px");
    }).observe(head);
  }

  // run показывает итог и перечитывает страницу. При конфликте (409) — не
  // перечитывает: иначе пропал бы набранный в форме текст, а он ещё нужен.
  // Отправленная форма после успеха сбрасывается до отрисованного сервером:
  // иначе refresh() принял бы отправленный текст за несохранённый и вернул его
  // в поле (комментарий, связь, массовая правка).
  function run(p, ok) {
    const from = trigger;
    const done = busy(trigger);
    trigger = null;
    const form = submitted;
    submitted = null;
    return p.then((res) => {
      if (ok) say(ok);
      if (form && form.isConnected) {
        form.reset();
        if (form.contains(document.activeElement)) document.activeElement.blur(); // отправлено: курсор обновление не держит
        if (form.closest(".yt-pop") && window.TBIssue) TBIssue.closePop(false);
      }
      return refresh().then(() => res);
    }).catch((e) => {
      // Ничего не менялось: перечитываем только ради селекта, иначе он показывал бы выбранное, а не серверное.
      if (e.cancelled) return from && from.matches && from.matches("select") ? refresh() : undefined;
      say(e.message, true);
      if (e.status !== 409) return refresh();
    }).finally(done);
  }

  // submitted — форма, чья отправка обрабатывается сейчас; run() забирает её
  // синхронно, в том же событии. Слушатель — раньше всех обработчиков отправки.
  let submitted = null;
  main.addEventListener("submit", (e) => {
    const f = e.target;
    submitted = f;
    setTimeout(() => { if (submitted === f) submitted = null; }, 0);
  }, true);

  // stale — пометка «страница не обновляется»: автообновление пропускает тики,
  // пока есть несохранённый ввод, и без пометки доска молча застывала.
  let skipped = 0;
  function stale(on) {
    let b = document.getElementById("stale");
    if (!on) {
      skipped = 0;
      if (b) b.hidden = true;
      return;
    }
    if (!b) {
      b = document.createElement("button");
      b.type = "button";
      b.id = "stale";
      b.textContent = T("js.app.stale");
      b.title = T("js.app.stale_hint");
      b.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:11;font-size:13px;padding:6px 12px;border-radius:6px;" +
        "background:#fff3bf;color:#5c3c00;border:1px solid #f08c00;cursor:pointer";
      b.addEventListener("click", () => refresh());
      document.body.append(b);
    }
    b.hidden = false;
  }

  // Автообновление раз в 15 с — только когда пользователь ничего не набирает,
  // не тащит карточку и ничего не выбрал: иначе обновление съело бы ввод.
  // Пропуск из-за ввода два тика подряд (30 с) — пометка «не обновляется».
  function typing() {
    if (selectOpen()) return true;
    if (main.querySelector(".jql-err.pinned:not([hidden])")) return true;
    if (document.querySelector(".combo, .yt-cmd")) return true; // открыт выбор спринта или окно команды
    if (main.querySelector("[data-settings]")) return true; // редактор процесса живёт в странице, не на сервере
    if (main.querySelector("details.rel-edit[open]")) return true; // правка релиза или спринта
    // Фокус в текстовом поле — человек вот-вот наберёт: перечитывание отняло
    // бы фокус. Список в фокусе — не ввод (после смены статуса фокус
    // возвращается на него), он держит обновление, только если изменён.
    const a = document.activeElement;
    if (a && (a.tagName === "TEXTAREA" || (a.tagName === "INPUT" && !/^(checkbox|radio|button|submit|hidden)$/.test(a.type)))) return true;
    if (a && a.tagName === "SELECT" && isDirty(a)) return true;
    if (main.querySelector(".yt-pop, [data-editing], .cl-edit-in[data-conflict]")) return true; // выбор поля или правка на месте (страница задачи)
    if (main.querySelector("details.edit[open]")) return true;
    if (main.querySelector("input.pick:checked")) return true;
    return dirtyFields().length > 0; // в какой-то форме набрано и не сохранено
  }
  setInterval(() => {
    if (document.hidden || inDrag()) return;
    if (held()) {
      owed = true;
      if (++skipped >= 2) stale(true);
      return;
    }
    refresh(true);
  }, 15000);
  // Отложенное — вскоре после того, как человек закончил; секунда тишины, чтобы не подменить страницу посреди щелчка.
  setInterval(() => {
    if (!owed || document.hidden || !quiet(1000) || inDrag() || typing()) return;
    owed = false;
    refresh(true);
  }, 1000);

  function taskID() {
    const el = main.querySelector("[data-task]");
    return el ? el.dataset.task : null;
  }

  function formJSON(form) {
    const out = {};
    new FormData(form).forEach((v, k) => { out[k] = typeof v === "string" ? v.trim() : v; });
    if ("tags" in out) out.tags = out.tags ? [out.tags] : [];
    return out;
  }

  // changedFields — поля формы, которые отличаются от отрисованных сервером.
  function changedFields(form) {
    const out = {};
    for (const el of form.elements) {
      if (!el.name) continue;
      let changed;
      if (el.tagName === "SELECT") changed = selectChanged(el);
      else if (el.type === "checkbox" || el.type === "radio") changed = el.checked !== el.defaultChecked;
      else changed = el.value !== el.defaultValue;
      if (changed) out[el.name] = typeof el.value === "string" ? el.value.trim() : el.value;
    }
    return out;
  }

  function plainForm(form) {
    const d = {};
    new FormData(form).forEach((v, k) => { d[k] = String(v).trim(); });
    return d;
  }
  // Правка и удаление комментариев.
  main.addEventListener("click", async (e) => {
    const ed = e.target.closest("button[data-comment-edit]");
    if (ed) {
      e.preventDefault();
      const li = ed.closest("li.entry");
      commentEditing(li.querySelector("form[data-form=comment-edit]"), true);
      li.querySelector("form[data-form=comment-edit] textarea").focus();
      return;
    }
    const cancel = e.target.closest("button[data-comment-cancel]");
    if (cancel) {
      e.preventDefault();
      const li = cancel.closest("li.entry");
      const f = li.querySelector("form[data-form=comment-edit]");
      resetEdit(f);
      commentEditing(f, false);
      return;
    }
    const editOpen = e.target.closest("button[data-sprint-edit-open]");
    if (editOpen) {
      e.preventDefault();
      const det = editOpen.closest("article.sprint").querySelector("details.rel-edit");
      if (det.open) { closeSprintEdit(det); return; }
      det.open = true;
      editOpen.setAttribute("aria-expanded", "true");
      const f = det.querySelector("input");
      f.focus();
      f.select();
      return;
    }
    const editCancel = e.target.closest("button[data-sprint-edit-cancel]");
    if (editCancel) {
      e.preventDefault();
      closeSprintEdit(editCancel.closest("details.rel-edit"));
      return;
    }
    const relCancel = e.target.closest("button[data-version-edit-cancel]");
    if (relCancel) {
      e.preventDefault();
      resetEdit(relCancel.form);
      const det = relCancel.closest("details");
      det.open = false;
      det.querySelector("summary").focus();
      return;
    }
    const purge = e.target.closest("button[data-history-purge]");
    if (purge) {
      e.preventDefault();
      if (!await yes(T("js.app.purge_confirm"))) return;
      run(api("DELETE", "/api/v1/comments/" + purge.dataset.historyPurge + "/history"), T("js.app.history_erased"));
      return;
    }
    const del = e.target.closest("button[data-comment-delete]");
    if (del) {
      e.preventDefault();
      const whose = del.dataset.author === ME ? T("js.app.own_comment") : T("js.app.comment_of", del.dataset.author);
      if (!await yes(T("js.app.delete_confirm", whose))) return;
      run(api("DELETE", "/api/v1/comments/" + del.dataset.commentDelete), T("js.app.comment_deleted"));
    }
  }, true);

  // Наблюдение и входящие.
  main.addEventListener("click", (e) => {
    const w = e.target.closest("button[data-watch]");
    if (w) {
      e.preventDefault();
      const on = w.dataset.on === "1";
      run(api("POST", "/api/v1/issues/" + w.dataset.watch + "/watch", { watch: on }), on ? T("js.app.watching") : T("js.app.unwatched"));
      return;
    }
    const all = e.target.closest("button[data-read-all]");
    if (all) {
      e.preventDefault();
      run(api("POST", "/api/v1/notifications/read", { all: true }), T("js.app.read_all"));
      return;
    }
    const one = e.target.closest("button[data-read]");
    if (one) {
      e.preventDefault();
      run(api("POST", "/api/v1/notifications/read", { ids: [Number(one.dataset.read)] }), T("js.app.read"));
      return;
    }
    // Переход из входящих к задаче отмечает уведомление прочитанным.
    const go = e.target.closest("a[data-notif]");
    if (go && go.closest(".notif.unread")) {
      fetch("/api/v1/notifications/read", {
        method: "POST", keepalive: true, credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ids: [Number(go.dataset.notif)] }),
      }).catch(() => {}); // переход важнее отметки: уведомление останется непрочитанным
    }
  }, true);

  // Вложения: файл уходит телом запроса, имя — в X-Filename (нестандартный
  // заголовок: чужой сайт без разрешения такой запрос не пошлёт).
  main.addEventListener("change", async (e) => {
    const inp = e.target.closest("input[data-attach]");
    if (!inp || !inp.files.length) return;
    const files = [...inp.files];
    inp.disabled = true;
    let ok = 0;
    try {
      for (const f of files) {
        const res = await TBErr.fetch("/api/v1/issues/" + inp.dataset.attach + "/attachments", {
          method: "POST", body: f, credentials: "same-origin",
          headers: { "X-Filename": encodeURIComponent(f.name), "Content-Type": f.type || "application/octet-stream" },
        });
        if (res.status === 401) throw TBErr.signedOut();
        if (!res.ok) throw new Error("\"" + f.name + "\": " + TBErr.text(res, await res.json().catch(() => null)));
        ok++;
      }
      say(T("js.app.attached", ok));
    } catch (err) {
      say((ok ? T("js.app.attached_err", ok) : "") + err.message, true);
    } finally {
      inp.disabled = false;
      inp.value = "";
      refresh();
    }
  });
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-attach-delete]");
    if (!b) return;
    e.preventDefault();
    if (!await yes(T("js.app.att_delete", b.dataset.name))) return;
    run(api("DELETE", "/api/v1/attachments/" + b.dataset.attachDelete), T("js.app.att_deleted"));
  }, true);

  // Массовая правка полей выбранных: всё или ничего.
  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-bulk-fields]");
    if (!f) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
    if (!ids.length) return;
    const d = plainForm(f);
    const body = { ids };
    const what = [];
    // Поля панели рисуются из реестра (fields.go): подпись и вид значения — в data-атрибутах.
    for (const el of f.elements) {
      const v = el.name && d[el.name];
      if (!v) continue;
      if (el.dataset.list) { body[el.name] = v.split(",").map((x) => x.trim()).filter(Boolean); what.push(el.dataset.list + " " + body[el.name].join(", ")); continue; }
      body[el.name] = el.hasAttribute("data-clear") && /^[-—]$/.test(v) ? "" : v;
      what.push(T("js.app." + el.dataset.what, body[el.name] || T("js.app.bf_clear")));
    }
    if (!what.length) { say(T("js.app.fill_one"), true); return; }
    if (!await yes(Tn("js.app.bulk_confirm", ids.length, what.join("; ")))) return;
    run(ack((x) => api("POST", "/api/v1/issues/bulk", { ...body, ...x })).catch((err) => {
      const fl = err.data && err.data.failures;
      if (fl && fl.length) err.message = T("js.app.nothing_changed") + fl.map((x) => "#" + x.id + ": " + x.error).join("; ");
      throw err;
    }), T("js.app.changed", ids.length));
  }, true);

  // Поиск: выбрать или удалить сохранённый фильтр (сохранение — диалог creators.filter).
  main.addEventListener("change", (e) => {
    const s = e.target.closest("select[data-filter-pick]");
    if (s && s.value) location.href = "/search?filter=" + encodeURIComponent(s.value);
  });
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-filter-delete]");
    if (!b) return;
    e.preventDefault();
    if (!await yes(T("js.app.filter_delete", b.dataset.name))) return;
    run(api("DELETE", "/api/v1/filters/" + b.dataset.filterDelete), T("js.app.filter_deleted"));
  }, true);
  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-release], form[data-version-edit]");
    if (!f) return;
    e.preventDefault();
    if (f.dataset.release) {
      const d = plainForm(f);
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? T("js.app.unclosed", sel.options[sel.selectedIndex].text) : "";
      if (!await yes(T("js.app.release_confirm") + what)) return;
      run(api("POST", "/api/v1/versions/" + f.dataset.release + "/release", d), T("js.app.released"));
    } else if (f.dataset.versionEdit) {
      run(keepTyped((x) => api("PATCH", "/api/v1/versions/" + x.dataset.versionEdit, editedForm(x)), f), T("js.app.release_saved"));
    }
  }, true);
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-unrelease], button[data-version-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.unrelease) {
      run(api("POST", "/api/v1/versions/" + b.dataset.unrelease + "/unrelease", {}), T("js.app.unreleased"));
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!await yes(n ? Tn("js.app.release_in_use", n) : T("js.app.release_delete"))) return;
    const q = new URLSearchParams({ confirm: n });
    run(api("DELETE", "/api/v1/versions/" + b.dataset.versionDelete + "?" + q), T("js.app.release_deleted"));
  }, true);

  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-sprint-start], form[data-sprint-complete], form[data-sprint-edit]");
    if (!f) return;
    e.preventDefault();
    const edited = (x) => {
      const d = editedForm(x);
      if ("capacity" in d) d.capacity = d.capacity === "" ? 0 : Number(d.capacity);
      return d;
    };
    if (f.dataset.sprintStart) {
      run(keepTyped((x) => api("POST", "/api/v1/sprints/" + x.dataset.sprintStart + "/start", edited(x)), f), T("js.app.sprint_started"));
    } else if (f.dataset.sprintComplete) {
      const d = plainForm(f);
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? T("js.app.unclosed", sel.options[sel.selectedIndex].text) : "";
      if (sel && sel.value === "new") {
        const fd = f.dataset;
        const base = T("js.app.cont_name", fd.name);
        const ns = await newSprint({ collect: true, name: base.length <= 60 ? base : "", goal: fd.goal, capacity: fd.capacity, title: T("js.app.cont_title"), ok: T("js.app.cont_ok") });
        if (!ns) return;
        d.new_sprint = ns;
      } else if (!await yes(T("js.app.sprint_complete") + what)) return;
      run(api("POST", "/api/v1/sprints/" + f.dataset.sprintComplete + "/complete", d), T("js.app.sprint_completed")).then(adoptedNote);
    } else if (f.dataset.sprintEdit) {
      // Сохранено — заголовок снова в режиме просмотра (закрыть до перерисовки, иначе refresh откроет форму обратно).
      run(keepTyped((x) => api("PATCH", "/api/v1/sprints/" + x.dataset.sprintEdit, edited(x)).then((r) => { closeSprintEdit(x.closest("details.rel-edit"), true); return r; }), f), T("js.app.sprint_saved"));
    }
  }, true);
  main.addEventListener("click", async (e) => {
    const wl = e.target.closest("button[data-worklog-delete]");
    if (wl) {
      e.preventDefault();
      if (!await yes(T("js.app.wl_confirm"))) return;
      if (wl.isConnected && window.TBIssue) TBIssue.closePop(false); // иначе обновление сбережёт выбор со старым списком
      run(api("DELETE", "/api/v1/worklog/" + wl.dataset.worklogDelete), T("js.app.wl_deleted"));
      return;
    }
    const b = e.target.closest("button[data-sprint-task], button[data-sprint-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.sprintTask) {
      run(api("PATCH", "/api/v1/issues/" + b.dataset.sprintTask, { sprint: "" }), T("js.app.in_backlog"));
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!await yes(n ? Tn("js.app.sprint_in_use", n) : T("js.app.sprint_delete"))) return;
    const q = new URLSearchParams({ confirm: n });
    run(api("DELETE", "/api/v1/sprints/" + b.dataset.sprintDelete + "?" + q), T("js.app.sprint_deleted"));
  }, true);
  // Один путь на сервере (PATCH sprint): правило «спринт ⇔ статус» там же —
  // из бэклога в спринт задача встаёт в To Do, обратно — в Backlog.
  let undoKey = null;
  function sayUndo(msg, undo) {
    say(msg);
    const b = document.createElement("button");
    b.type = "button";
    b.className = "toast-undo";
    b.textContent = T("js.app.undo");
    let used = false;
    const off = () => { if (undoKey) document.removeEventListener("keydown", undoKey, true); undoKey = null; toast.classList.remove("has-undo"); };
    const go = () => { if (used) return; used = true; off(); toast.className = ""; undo(); };
    b.addEventListener("click", go);
    undoKey = (e) => {
      if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.code === "KeyZ" &&
        !e.target.matches("input:not([type=checkbox]):not([type=radio]), textarea, select")) { e.preventDefault(); go(); }
    };
    document.addEventListener("keydown", undoKey, true);
    toast.append(" ", b);
    toast.classList.add("has-undo");
    clearTimeout(say.t);
    say.t = setTimeout(() => { off(); toast.className = ""; }, 10000);
  }

  // moveSprint — одна задача в спринт (sprint — номер) или из него ("").
  function moveSprint(pick, sprint, el) {
    const d = pick.dataset, id = d.pickOf;
    const done = busy(el || trigger);
    trigger = null;
    return ack((x) => api("PATCH", "/api/v1/issues/" + id, { sprint: sprint, ...x })).then((t) => {
      const st = t.status !== d.pickStatus ? " (" + d.pickStatusLabel + " → " + t.status_label + ")" : "";
      const msg = t.next_sprint ? T("js.app.joined_sprint", d.pickHandle, T("js.app.next_sprint")) + st
        : sprint === "" ? (d.pickSprint === "next" ? T("js.app.unmarked", d.pickHandle) : T("js.app.left_sprint", d.pickHandle, d.pickSprintName)) + st
        : T("js.app.joined_sprint", d.pickHandle, t.sprint) + st;
      return refresh().then(() => sayUndo(msg, () => {
        // Обратный переход статуса матрица может не разрешать (Blocked → Backlog → Blocked
        // нет): тогда возвращается только спринт, а статус ставит правило «спринт ⇔ статус».
        const back = { sprint: d.pickSprint || "", status: d.pickStatus, if_updated_at: t.updated_at };
        run(api("PATCH", "/api/v1/issues/" + id, back).catch((e) => {
          if (e.status !== 400) throw e;
          return api("PATCH", "/api/v1/issues/" + id, { sprint: d.pickSprint || "", if_updated_at: t.updated_at });
        }), T("js.app.undone"));
      }));
    }).catch((e) => {
      if (e.cancelled) return refresh();
      say(e.message, true);
      if (e.status !== 409) return refresh();
    }).finally(done);
  }

  function bulkFail(e) {
    const f = e.data && e.data.failures;
    if (f && f.length) e.message = T("js.app.nothing_changed") + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
    throw e;
  }
  function pickedIDs() { return [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value)); }

  // bulkSprint — выбранные в спринт по имени или из спринтов (backlog). Сначала пробный прогон: итог по спринтам.
  async function bulkSprint(sprint, el) {
    const ids = pickedIDs();
    if (!ids.length) return;
    const done = busy(el);
    try {
      const body = { ids, sprint };
      let acked = {};
      // Пробный прогон тоже проверяет DoR: подтверждение берём здесь и переносим на настоящий.
      const dry = await ack((x) => { acked = x; return api("POST", "/api/v1/issues/bulk", { ...body, ...x, dry_run: true }); }).catch(bulkFail);
      const lines = (dry.sprints || []).map((s) => T("js.app.dry_line", s.name, s.points_before, s.points_after) +
        (s.capacity != null ? T("js.app.dry_capacity", s.capacity) : "") + (s.velocity ? T("js.app.dry_velocity", s.velocity) : "") +
        T("js.app.dry_tasks", s.tasks_before, s.tasks_after));
      const name = sprint === "next" ? T("js.app.next_sprint") : sprint;
      const what = sprint === "backlog" ? Tn("js.app.bs_remove_q", ids.length) : Tn("js.app.bs_add_q", ids.length, name);
      if (!await yes(what + (lines.length ? "\n\n" + lines.join("\n") : ""))) return;
      await api("POST", "/api/v1/issues/bulk", { ...body, ...acked }).catch(bulkFail);
      main.querySelectorAll("input.pick:checked").forEach((c) => { c.checked = false; });
      say(sprint === "backlog" ? T("js.app.bs_back", ids.length) : T("js.app.bs_added", name, ids.length));
      await refresh();
    } catch (e) {
      if (e.cancelled) return;
      say(e.message, true);
      if (e.status !== 409) await refresh();
    } finally { done(); }
  }

  async function markNext(ids) {
    try {
      await ack((x) => api("POST", "/api/v1/issues/bulk", { ids, sprint: "next", ...x })).catch(bulkFail);
      say(T("js.app.bs_added", T("js.app.next_sprint"), ids.length));
    } catch (e) {
      if (e.cancelled) return;
      say(e.message, true);
    }
    await refresh();
  }

  // Выбор спринта — ARIA combobox + listbox: поиск по имени, группы Active и
  // Planned, закрытых нет; стрелки, Enter, Esc, фокус возвращается на кнопку.
  // Пустой запрос: идущий и ближайшие запланированные по дате начала — сверху.
  let combo = null;
  function closeCombo(focusBack) {
    if (!combo) return;
    const c = combo;
    combo = null;
    c.box.remove();
    document.removeEventListener("mousedown", c.outside, true);
    c.btn.setAttribute("aria-expanded", "false");
    if (!focusBack) return;
    let b = c.btn.isConnected ? c.btn : null;
    for (const q of c.sels) { if (b) break; b = document.querySelector(q); }
    if (b) b.focus();
  }
  const ymd = (d) => d ? d.slice(8, 10) + "." + d.slice(5, 7) : "";
  const NEW_SPRINT = "__new";
  // openPicker — общий комбобокс у кнопки btn. spec: listLabel, placeholder, inputLabel;
  // load(q) -> { groups: [{ title, items: [{ value, name, info }] }], empty } (можно промисом;
  // delay — задержка набора, мс); extra — { value, label, quiet } пункт «+ New…» в конце; quiet — сам не выбирается:
  // Enter до прихода подсказок не должен заводить новое;
  // choose(o, typed) — выбранный <li> (o.dataset.value) и набранное в поиске.
  function openPicker(btn, spec) {
    closeCombo(false);
    const box = document.createElement("div");
    box.className = "combo";
    const input = document.createElement("input");
    const list = document.createElement("ul");
    list.id = "combo-list";
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", spec.listLabel);
    input.type = "text";
    input.placeholder = spec.placeholder;
    input.autocomplete = "off";
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-label", spec.inputLabel);
    input.setAttribute("aria-expanded", "true");
    input.setAttribute("aria-controls", list.id);
    input.setAttribute("aria-autocomplete", "list");
    box.append(input, list);
    let opts = [], cur = -1, seq = 0, timer = 0;
    const mark = (i) => {
      cur = opts.length ? (i + opts.length) % opts.length : -1;
      opts.forEach((o, j) => o.setAttribute("aria-selected", j === cur ? "true" : "false"));
      if (cur >= 0) {
        const o = opts[cur];
        input.setAttribute("aria-activedescendant", o.id);
        if (o.offsetTop < list.scrollTop) list.scrollTop = o.offsetTop;
        else if (o.offsetTop + o.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = o.offsetTop + o.offsetHeight - list.clientHeight;
      }
      else input.removeAttribute("aria-activedescendant");
    };
    const render = (res) => {
      list.textContent = "";
      opts = [];
      cur = -1;
      input.removeAttribute("aria-activedescendant");
      for (const g of res.groups) {
        if (!g.items.length) continue;
        if (g.title) {
          const h = document.createElement("li");
          h.className = "combo-group";
          h.setAttribute("role", "presentation");
          h.textContent = g.title;
          list.append(h);
        }
        for (const it of g.items) {
          const o = document.createElement("li");
          o.id = "combo-opt-" + opts.length;
          o.setAttribute("role", "option");
          o.dataset.value = it.value;
          const name = document.createElement("span");
          name.textContent = it.name;
          o.append(name);
          if (it.info) {
            const info = document.createElement("small");
            info.textContent = it.info;
            o.append(info);
          }
          list.append(o);
          opts.push(o);
        }
      }
      if (!opts.length) {
        const e = document.createElement("li");
        e.className = "combo-empty";
        e.setAttribute("role", "presentation");
        e.textContent = res.empty;
        list.append(e);
      }
      if (spec.extra) {
        const nw = document.createElement("li");
        nw.id = "combo-opt-" + opts.length;
        nw.className = "combo-new";
        nw.setAttribute("role", "option");
        nw.dataset.value = spec.extra.value;
        nw.textContent = spec.extra.label;
        list.append(nw);
        opts.push(nw);
      }
      if (opts.length === 1 && spec.extra && spec.extra.quiet) opts[0].setAttribute("aria-selected", "false");
      else mark(0);
    };
    const draw = () => {
      const r = spec.load(input.value.trim());
      if (!r || !r.then) { render(r); return; }
      const my = ++seq;
      r.then((res) => { if (my === seq && combo && combo.box === box) render(res); });
    };
    const choose = (o) => {
      if (!o) return;
      closeCombo(true);
      spec.choose(o, input.value.trim());
    };
    input.addEventListener("input", () => {
      clearTimeout(timer);
      if (spec.delay) timer = setTimeout(draw, spec.delay); else draw();
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown") { e.preventDefault(); mark(cur + 1); }
      else if (e.key === "ArrowUp") { e.preventDefault(); mark(cur - 1); }
      else if (e.key === "Home" && e.altKey) { e.preventDefault(); mark(0); }
      else if (e.key === "Enter") { e.preventDefault(); choose(opts[cur]); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeCombo(true); }
      else if (e.key === "Tab") closeCombo(false);
    });
    list.addEventListener("mousedown", (e) => e.preventDefault()); // фокус остаётся в поле
    list.addEventListener("click", (e) => choose(e.target.closest("[role=option]")));
    const outside = (e) => { if (!box.contains(e.target) && e.target !== btn) closeCombo(false); };
    document.addEventListener("mousedown", outside, true);
    combo = { box, btn, outside, sels: selectorsOf(btn) };
    btn.setAttribute("aria-expanded", "true");
    (btn.closest("dialog") || document.body).append(box); // под модальным окном список был бы не виден
    const r = btn.getBoundingClientRect();
    box.style.left = Math.max(8, Math.min(r.left, innerWidth - box.offsetWidth - 8)) + "px";
    const below = r.bottom + 4;
    box.style.top = (below + box.offsetHeight > innerHeight && r.top > box.offsetHeight + 8 ? r.top - box.offsetHeight - 4 : below) + "px";
    draw();
    input.focus({ preventScroll: true });
  }

  async function openCombo(btn) {
    closeCombo(false);
    const mode = btn.dataset.sprintPick;
    const bulk = mode === "bulk";
    // plan, plan-bulk — экран планирования (plan.js): значение — номер спринта, выбор отдаётся ему.
    const plan = mode === "plan" || mode === "plan-bulk";
    const pick = bulk || plan ? null : btn.closest(".sprint-pick");
    // Спринты общие для всех проектов: один список на всех.
    let list0;
    try {
      list0 = await apiAll("/api/v1/sprints");
    } catch (e) { say(e.message, true); return; }
    const seen = new Map();
    for (const s of list0) {
      if (s.state === "closed" || (!bulk && !plan && String(s.id) === pick.dataset.pickSprint)) continue;
      seen.set(bulk ? s.name : String(s.id), { ...s });
    }
    const all = [...seen.values()].sort((a, b) => (a.state === "active" ? 0 : 1) - (b.state === "active" ? 0 : 1) ||
      (a.start_date ? 0 : 1) - (b.start_date ? 0 : 1) || String(a.start_date || "").localeCompare(String(b.start_date || "")) || a.id - b.id);
    openPicker(btn, {
      listLabel: T("js.app.sprints"),
      placeholder: T("js.app.search_sprints"),
      inputLabel: bulk || mode === "plan-bulk" ? T("js.app.combo_bulk") : plan ? T("js.app.combo_one") : T("js.app.combo_handle", pick.dataset.pickHandle),
      extra: { value: NEW_SPRINT, label: T("js.app.new_sprint_opt") },
      load(q) {
        q = q.toLowerCase();
        const groups = [["active", T("js.app.g_active")], ["planned", T("js.app.g_planned")]].map(([state, title]) => ({
          title,
          items: all.filter((s) => s.state === state && (!q || s.name.toLowerCase().includes(q))).map((s) => {
            const dates = s.start_date || s.end_date ? ymd(s.start_date) + "–" + ymd(s.end_date) + " · " : "";
            return { value: bulk ? s.name : String(s.id), name: s.name, info: dates + s.points + (s.capacity != null ? " / " + s.capacity : "") + " SP" };
          }),
        }));
        // «Следующий спринт» есть всегда и стоит последним: Enter по-прежнему берёт идущий.
        const label = T("js.app.next_sprint"), planned = all.find((s) => s.state === "planned" && !s.demo);
        if ((bulk || plan || pick.dataset.pickSprint !== "next") && label.toLowerCase().includes(q)) {
          groups.push({ title: "", items: [{ value: "next", name: label, info: planned ? planned.name : T("js.app.next_wait") }] });
        }
        return { groups, empty: all.length ? T("js.app.no_match") : T("js.app.no_open_sprints") };
      },
      async choose(o) {
        let v = o.dataset.value;
        if (v === NEW_SPRINT) {
          const sp = await newSprint();
          if (!sp) return;
          v = bulk ? sp.name : String(sp.id);
        }
        // «Следующий» на экране планирования разрешает сервер: пакетной правкой, а не номером.
        if (plan && v === "next") markNext(btn.dataset.planOf ? [Number(btn.dataset.planOf)] : pickedIDs());
        else if (plan) { if (window.TB.onPlanPick) window.TB.onPlanPick(btn, v); }
        else if (bulk) bulkSprint(v, btn);
        else moveSprint(pick, v, btn.isConnected ? btn : null);
      },
    });
  }

  // newLinked — «+ New issue» из выбора связи. В форме страницы тип назван от лица открытой задачи, в диалоге — от
  // лица новой, поэтому он обратный.
  const NEW_ISSUE = "__new";
  const REVERSE = { blocks: "blocked_by", blocked_by: "blocks", relates_to: "relates_to", subtask_of: "parent_of", parent_of: "subtask_of", duplicates: "duplicated_by", duplicated_by: "duplicates" };
  function newLinked(form, btn, typed) {
    const key = form.dataset.linkNew;
    newIssue({ dataset: { linkTo: key, linkType: REVERSE[form.elements.type.value], linkLabel: key + " " + form.dataset.linkTitle, summary: typed } }, btn);
  }

  // «Add link»: кнопка выбора задачи открывает тот же комбобокс с поиском по API;
  // выбранный ключ уходит в скрытое поле формы.
  function openLinkPick(btn) {
    const form = btn.closest("form");
    openPicker(btn, {
      listLabel: T("js.app.link_issues"),
      placeholder: T("js.app.link_search"),
      inputLabel: T("js.app.link_issues"),
      extra: form.dataset.linkNew ? { value: NEW_ISSUE, label: T("js.app.link_new"), quiet: true } : null,
      delay: 200,
      async load(q) {
        const q1 = q.replace(/^#/, "");
        if (!q1) return { groups: [], empty: T("js.app.link_type") };
        try {
          const r = await api("GET", "/api/v1/issues?limit=8&q=" + encodeURIComponent(q1));
          return { groups: [{ title: "", items: (r.items || []).map((t) => ({ value: t.key || String(t.id), name: (t.key || "#" + t.id) + " " + t.title })) }], empty: T("js.app.link_none") };
        } catch (x) { return { groups: [], empty: x.message }; }
      },
      choose(o, typed) {
        if (o.dataset.value === NEW_ISSUE) { newLinked(form, btn, typed); return; }
        form.elements.to.value = o.dataset.value;
        btn.textContent = o.firstChild.textContent;
        form.querySelector("button:not([type=button])").focus();
      },
    });
  }
  window.addEventListener("scroll", () => { if (combo) closeCombo(false); }, { passive: true });

  main.addEventListener("click", (e) => {
    const open = e.target.closest("button[data-sprint-pick]");
    if (open) {
      e.preventDefault();
      if (combo && combo.btn === open) closeCombo(true);
      else openCombo(open);
      return;
    }
    const lp = e.target.closest("button[data-link-pick]");
    if (lp) {
      e.preventDefault();
      if (combo && combo.btn === lp) closeCombo(true);
      else openLinkPick(lp);
      return;
    }
    const q = e.target.closest("button[data-sprint-quick]");
    if (q) { e.preventDefault(); moveSprint(q.closest(".sprint-pick"), q.dataset.sprintId, q); return; }
    const rm = e.target.closest("button[data-sprint-remove]");
    if (rm) { e.preventDefault(); moveSprint(rm.closest(".sprint-pick"), "", rm); return; }
    const um = e.target.closest("button[data-next-remove]");
    if (um) {
      e.preventDefault();
      run(api("PATCH", "/api/v1/issues/" + um.dataset.nextRemove, { sprint: "" }), T("js.app.unmarked", um.dataset.handle));
      return;
    }
    const brm = e.target.closest("button[data-bulk-sprint-remove]");
    if (brm) { e.preventDefault(); bulkSprint("backlog", brm); }
  });
  // Клавиши s / Shift+S на выбранной строке (keys.js): «→ Sprint N» и выбор спринта.
  document.addEventListener("tb:sprint", (e) => {
    const row = e.detail.row;
    const b = row && row.querySelector(e.detail.choose ? "button[data-sprint-pick]" : "button[data-sprint-quick]");
    if (b) { remember(b); b.click(); }
    else say(e.detail.choose ? T("js.app.no_sprint_choose") : T("js.app.no_sprint_quick"), true);
  });

  // announceCreated — тост «Created KEY Title in Backlog / in Sprint N — Open» со
  // ссылкой на задачу и подсветка новой строки: новая задача не должна «пропадать» из
  // списка, в который смотрел владелец.
  function announceCreated(t) {
    const title = t.title.length > 60 ? t.title.slice(0, 59) + "…" : t.title;
    toast.textContent = T("js.app.created");
    const a = document.createElement("a");
    a.href = "/browse/" + (t.key || t.id);
    a.textContent = (t.key || "#" + t.id) + " " + title;
    toast.append(a, t.sprint ? T("js.app.in_sprint", t.sprint) : t.next_sprint ? T("js.app.in_sprint", T("js.app.next_sprint"))
      : t.category === "backlog" ? T("js.app.in_backlog_suffix") : " · " + t.status_label);
    const notes = t.notes || [];
    if (notes.length) toast.append(". " + notes.join(" "));
    toast.className = "show has-link" + (notes.length ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, notes.length ? 15000 : 8000);
    const row = main.querySelector('[data-id="' + t.id + '"]');
    if (row) {
      row.classList.add("just-created");
      row.scrollIntoView({ block: "nearest" });
      setTimeout(() => row.classList.remove("just-created"), 4000);
    }
  }

  main.addEventListener("submit", (e) => {
    const form = e.target.closest("form[data-form]");
    if (!form) return;
    e.preventDefault();
    const data = formJSON(form);
    const id = taskID();
    switch (form.dataset.form) {
      case "edit": {
        // Только изменённые поля и updated_at, который видела форма: правка не
        // затрёт то, что агент записал, пока форма была открыта.
        const changed = changedFields(form);
        if (!Object.keys(changed).length) { say(T("js.app.nothing_to_save")); break; }
        changed.if_updated_at = form.dataset.updated;
        if ("tags" in changed) changed.tags = changed.tags ? [changed.tags] : [];
        if (changed.status === "") delete changed.status;
        run(withLabels((b) => ack((x) => api("PATCH", "/api/v1/issues/" + id, { ...b, ...x })), changed), T("js.app.saved"));
        break;
      }
      case "comment":
        run(api("POST", "/api/v1/issues/" + id + "/comments", data), T("js.app.comment_added"));
        break;
      case "comment-edit":
        run(keepTyped((f) => api("PATCH", "/api/v1/comments/" + f.dataset.entry,
          { text: f.elements.text.value.trim(), if_seen: { text: seenValue(f.elements.text) } }), form), T("js.app.comment_edited"));
        break;
      case "worklog":
        if (data.remaining_hours === "") delete data.remaining_hours;
        else data.remaining_hours = Number(String(data.remaining_hours).replace(",", "."));
        run(api("POST", "/api/v1/issues/" + id + "/worklog", data).then((w) => { form.reset(); return w; }), T("js.app.time_logged"));
        break;
      case "link":
        data.to = String(data.to).replace("#", "").trim();
        if (!data.to) { say(T("js.app.link_pick_first"), true); break; }
        run(api("POST", "/api/v1/issues/" + id + "/links", data), T("js.app.link_added"));
        break;
    }
  });

  main.addEventListener("toggle", (e) => {
    const d = e.target;
    if (d.matches && d.matches("details.yt-add") && d.open) { const b = d.querySelector("[data-link-pick]"); if (b) openLinkPick(b); }
  }, true);

  // Страница из bfcache возвращается с последним выбором в фильтрах, а список — по адресу.
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) document.querySelectorAll("form[data-autosubmit][autocomplete=off]").forEach((f) => f.reset());
  });

  // Фильтры применяются сразу, без кнопки.
  main.addEventListener("change", (e) => {
    const f = e.target.closest("form[data-autosubmit]") || (e.target.form && e.target.form.matches("form[data-autosubmit]") ? e.target.form : null);
    if (f) { f.requestSubmit ? f.requestSubmit() : f.submit(); return; }
    const pr = e.target.closest("select[data-priority-of]");
    if (pr) {
      run(api("PATCH", "/api/v1/issues/" + pr.dataset.priorityOf, { priority: pr.value }), T("js.app.priority_set", pr.value));
      return;
    }
    const sel = e.target.closest("select[data-status-of]");
    if (sel) {
      run(ack((x) => api("PATCH", "/api/v1/issues/" + sel.dataset.statusOf, { status: sel.value, ...x })), T("js.app.status_changed"));
      return;
    }
    if (e.target.matches("input.pick")) updateBulk();
    if (e.target.matches("form[data-form=edit] [name=project]")) projectChanged(e.target);
  });

  // projectChanged — перенос в проект с другим процессом: если там нет
  // текущего статуса, предлагаем выбрать новый (по умолчанию — той же категории).
  async function projectChanged(sel) {
    const form = sel.form;
    const box = form.querySelector("[data-status-map]");
    const pick = box.querySelector("select");
    const cur = form.dataset.status, cat = form.dataset.category;
    let wf;
    try { wf = await api("GET", "/api/v1/projects/" + encodeURIComponent(sel.value || "-") + "/workflow"); }
    catch (e) { say(e.message, true); return; }
    pick.innerHTML = "";
    box.hidden = true;
    if (wf.statuses.some((s) => s.key === cur) || sel.value === sel.querySelector("option[selected]")?.value) return;
    const def = wf.statuses.find((s) => s.category === cat) || wf.statuses.find((s) => s.category === "backlog");
    for (const s of wf.statuses) {
      const o = new Option(s.label, s.key, false, def && s.key === def.key);
      pick.add(o);
    }
    box.querySelector("[data-wf-name]").textContent = wf.name;
    box.hidden = false;
  }

  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.setStatus) {
      const st = b.dataset.setStatus;
      const body = { status: st };
      const cat = b.dataset.category;
      if (cat === "waiting" || cat === "cancelled") {
        const why = await askText(cat === "waiting" ? T("js.app.why_waiting", b.textContent.trim()) : T("js.app.why_cancelled"));
        if (why === null) return;
        if (why.trim()) body.comment = why.trim();
      }
      run(ack((x) => api("PATCH", "/api/v1/issues/" + taskID(), { ...body, ...x })), T("js.app.status_changed"));
    } else if (b.dataset.unlink) {
      const q = new URLSearchParams({ type: b.dataset.unlink, to: b.dataset.to });
      run(api("DELETE", "/api/v1/issues/" + taskID() + "/links?" + q), T("js.app.link_removed"));
    } else if (b.dataset.move) {
      const row = b.closest("li.row");
      const sib = b.dataset.move === "up" ? prevRow(row) : nextRow(row);
      if (!sib) return;
      const body = {};
      body[b.dataset.move === "up" ? "before" : "after"] = Number(sib.dataset.id);
      run(api("POST", "/api/v1/issues/" + row.dataset.id + "/move", body));
    } else if (b.dataset.bulkStatus || b.hasAttribute("data-bulk-apply")) {
      const v = b.dataset.bulkStatus || main.querySelector("[data-bulk-select]").value;
      const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
      if (!ids.length) return;
      const [kind, key] = v.split(":");
      const body = { ids };
      body[kind === "category" ? "category" : "status"] = key;
      run(ack((x) => api("POST", "/api/v1/issues/bulk", { ...body, ...x })).catch((e) => {
        const f = e.data && e.data.failures;
        if (f && f.length) e.message = T("js.app.nothing_changed") + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
        throw e;
      }), T("js.app.changed", ids.length));
    }
  });

  // Общее для скриптов отдельных страниц (issue.js): тот же API, тот же
  // индикатор и перечитывание, то же правило про несохранённый ввод.
  window.TB = { yes, askText, openDialog, formDialog, keyedDialog, slug, newProject, newRelease, creators, api, apiAll, run, refresh, keepTyped, seenValue, resetEdit, say, sayUndo, withLabels, ack, me: ME, hooks };

  function prevRow(r) { let p = r.previousElementSibling; while (p && !p.matches("li.row")) p = p.previousElementSibling; return p; }
  function nextRow(r) { let n = r.nextElementSibling; while (n && !n.matches("li.row")) n = n.nextElementSibling; return n; }

  function updateBulk() {
    const bar = main.querySelector("[data-bulk]");
    if (!bar) return;
    const n = main.querySelectorAll("input.pick:checked").length;
    bar.hidden = n === 0;
    let pts = 0;
    for (const c of main.querySelectorAll("input.pick:checked")) pts += Number((c.closest("[data-points]") || { dataset: {} }).dataset.points) || 0;
    bar.querySelector("[data-bulk-count]").textContent = T("js.app.selected", n) + (pts ? " · " + pts + " SP" : "");
    const sp = bar.querySelector("[data-sprint-pick=bulk]");
    if (sp) sp.textContent = T("js.app.add_n_sprint", n);
  }

  // Доска: карточку в колонку — смена статуса. Бэклог: строку на строку — новый ранг.
  main.addEventListener("dragstart", (e) => {
    const el = e.target.closest("[draggable=true][data-id]");
    if (!el) return;
    dragging = el;
    el.classList.add("dragging");
    if (el.matches(".card")) main.querySelectorAll("[data-drop-status], [data-drop-cat]").forEach((c) => {
      if (dropTarget(el, c)) c.classList.add("can-drop");
    });
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", el.dataset.id);
  });
  main.addEventListener("dragend", () => {
    if (dragging) dragging.classList.remove("dragging");
    dragging = null;
    main.querySelectorAll(".drop-before, .drop-after, .drop-col, .can-drop").forEach((x) => x.classList.remove("drop-before", "drop-after", "drop-col", "can-drop"));
  });

  // dropTarget — в какой статус уйдёт карточка, брошенная в колонку, или null,
  // если процесс задачи такого перехода не разрешает (сервер всё равно проверит).
  function dropTarget(card, col) {
    const allowed = (card.dataset.allowed || "").split(" ").filter(Boolean);
    if (col.dataset.dropStatus) return allowed.includes(col.dataset.dropStatus) ? col.dataset.dropStatus : null;
    const cur = card.closest("[data-drop-cat]");
    if (cur && cur.dataset.dropCat === col.dataset.dropCat) return null;
    for (const pair of (card.dataset.catTargets || "").split(" ")) {
      const [cat, st] = pair.split("=");
      if (cat === col.dataset.dropCat) return st;
    }
    return null;
  }
  // В сгруппированном списке порядок меняется только внутри группы: чужой эпик перетаскиванием не назначается.
  const sameGroup = (a, b) => a.closest("[data-group]") === b.closest("[data-group]");
  main.addEventListener("dragover", (e) => {
    if (!dragging) return;
    const col = e.target.closest("[data-drop-status], [data-drop-cat]");
    const row = e.target.closest("ol.ranked li.row");
    if (col && dragging.matches(".card") && dropTarget(dragging, col)) {
      e.preventDefault();
      main.querySelectorAll(".drop-col").forEach((x) => x !== col && x.classList.remove("drop-col"));
      col.classList.add("drop-col");
    } else if (row && dragging.matches("li.row") && row !== dragging && sameGroup(row, dragging)) {
      e.preventDefault();
      const after = e.clientY > row.getBoundingClientRect().top + row.offsetHeight / 2;
      main.querySelectorAll(".drop-before, .drop-after").forEach((x) => x.classList.remove("drop-before", "drop-after"));
      row.classList.add(after ? "drop-after" : "drop-before");
    }
  });
  main.addEventListener("drop", (e) => {
    if (!dragging) return;
    e.preventDefault();
    const id = dragging.dataset.id;
    const col = e.target.closest("[data-drop-status], [data-drop-cat]");
    const row = e.target.closest("ol.ranked li.row");
    if (col && dragging.matches(".card")) {
      const st = dropTarget(dragging, col);
      if (st) run(ack((x) => api("PATCH", "/api/v1/issues/" + id, { status: st, ...x })), T("js.app.status_changed"));
    } else if (row && row !== dragging && sameGroup(row, dragging)) {
      const after = row.classList.contains("drop-after");
      const body = {};
      body[after ? "after" : "before"] = Number(row.dataset.id);
      run(api("POST", "/api/v1/issues/" + id + "/move", body));
    }
  });
})();
