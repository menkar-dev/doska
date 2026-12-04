// taskboard: немного ванильного JS поверх серверных страниц.
// Всё меняется через REST /api, после чего #main перечитывается с сервера —
// своего состояния у страницы нет, поэтому и рассинхрона нет.
(function () {
  "use strict";
  const OWNER = document.body.dataset.owner || "владелец";
  const main = document.getElementById("main");
  const toast = document.getElementById("toast");
  let dragging = null;

  function say(msg, bad) {
    toast.textContent = msg;
    toast.className = "show" + (bad ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, bad ? 6000 : 2500);
  }

  async function api(method, url, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    const r = await fetch(url, opt);
    if (r.status === 401) { // cookie истекла или токен сменили — на вход и обратно сюда
      location.href = "/login?next=" + encodeURIComponent(location.pathname + location.search);
      throw new Error("нужен вход");
    }
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(data.error || r.statusText);
      err.status = r.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  // hooks — { save(): state, restore(state) } страниц со своим состоянием
  // поверх серверной разметки (issue.js); refresh зовёт их вокруг подмены #main.
  const hooks = [];

  // refresh перечитывает текущую страницу и подменяет #main.
  async function refresh() {
    const r = await fetch(location.href, { cache: "no-store" });
    if (!r.ok) return;
    const doc = new DOMParser().parseFromString(await r.text(), "text/html");
    const fresh = doc.getElementById("main");
    if (!fresh) return;
    stale(false);
    const open = [...main.querySelectorAll("details[open]")].map(detailsKey);
    const typed = dirtyFields();
    const board = main.querySelector(".board");
    const left = board ? board.scrollLeft : 0, top = board ? board.scrollTop : 0;
    // Страница может держать то, что живёт поверх отрисованного сервером
    // (правка на месте на странице задачи): снять до подмены, вернуть после.
    const kept = hooks.map((h) => h.save());
    main.innerHTML = fresh.innerHTML;
    snapshot(main);
    hooks.forEach((h, i) => h.restore(kept[i]));
    // Доска — свой контейнер прокрутки (вбок и вниз): без этого обновление
    // возвращало её к первой колонке и первой карточке.
    const nb = (left || top) && main.querySelector(".board");
    if (nb) { nb.scrollLeft = left; nb.scrollTop = top; }
    for (const d of main.querySelectorAll("details")) if (open.includes(detailsKey(d))) d.open = true;
    restoreFields(typed);
    document.title = doc.title;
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
  // snapshot — запомнить в data-init значения полей, как их отрисовал сервер
  // (DOSKA-57). «Изменено» — только отличие от этого снимка: ни пустой
  // скрытый список, ни textarea без placeholder, ни поле JQL с запросом
  // больше не держат автообновление.
  const fieldSel = "input, textarea, select";
  function snapshot(root) {
    for (const el of root.querySelectorAll(fieldSel)) el.dataset.init = fieldValue(el);
  }
  snapshot(main);
  // saveOnChange — списки, которые сохраняют выбор сразу: они не бывают «изменены».
  const saveOnChange = "select[data-status-of], select[data-priority-of], select[data-sprint-of], select[data-filter-pick]";
  function isDirty(el) {
    if (el.matches(saveOnChange) || el.type === "hidden" || el.matches("input.pick") || (el.form && el.form.matches("form[data-autosubmit]"))) return false;
    return el.dataset.init !== undefined && fieldValue(el) !== el.dataset.init;
  }

  // dirtyFields — поля форм с несохранённым вводом (значение не то, что
  // отрисовал сервер). Перечитывание страницы их не трогает: иначе набранное
  // имя нового спринта молча пропадало, и спринт заводился «Спринтом N».
  // Фильтры (data-autosubmit) и галки выбора — не ввод.
  function dirtyFields() {
    const out = [];
    for (const el of main.querySelectorAll(fieldSel)) {
      if (!el.name || !el.form || !isDirty(el)) continue;
      out.push({ form: el.form.cloneNode(false).outerHTML, name: el.name, value: el.value, checked: el.checked });
    }
    return out;
  }
  // selectChanged — список выбран не так, как отрисовал сервер. Без атрибута
  // selected браузер выбирает первый пункт, а defaultSelected у него false:
  // сравнивать по пунктам нельзя, иначе такой список «изменён» с загрузки и
  // автообновление не идёт никогда (BOARD-40).
  function selectChanged(el) {
    if (el.multiple) return [...el.options].some((o) => o.selected !== o.defaultSelected);
    const def = [...el.options].findIndex((o) => o.defaultSelected);
    return el.selectedIndex !== (def < 0 ? 0 : def);
  }
  function restoreFields(list) {
    for (const f of list) {
      const form = [...main.querySelectorAll("form")].find((x) => x.cloneNode(false).outerHTML === f.form);
      const el = form && form.elements[f.name];
      if (!el || el instanceof RadioNodeList) continue;
      if (el.type === "checkbox" || el.type === "radio") el.checked = f.checked;
      else el.value = f.value;
      const d = el.closest("details");
      if (d) d.open = true;
    }
  }

  // withLabels — запись с метками: если среди них есть незаведённые, сервер
  // отвечает 400 с unknown_labels; спрашиваем и повторяем с create_labels.
  function withLabels(send, body) {
    return send(body).catch((e) => {
      const miss = e.data && e.data.unknown_labels;
      if (!miss || !miss.length) throw e;
      if (!confirm("Таких меток ещё нет: " + miss.join(", ") + ". Завести их?")) throw e;
      return send(Object.assign({}, body, { create_labels: true }));
    });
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
    const done = busy(trigger);
    trigger = null;
    const form = submitted;
    submitted = null;
    return p.then((res) => {
      if (ok) say(ok);
      if (form && form.isConnected) form.reset();
      return refresh().then(() => res);
    }).catch((e) => { say(e.message, true); if (e.status !== 409) return refresh(); })
      .finally(done);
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
      b.textContent = "Page is not auto-refreshing: unsaved input. Refresh";
      b.title = "Unsaved input is kept on refresh";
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
    if (document.querySelector(".combo")) return true; // открыт выбор спринта
    if (main.querySelector("[data-settings]")) return true; // редактор процесса живёт в странице, не на сервере
    if (main.querySelector("details.rel-edit[open]")) return true; // правка релиза или спринта
    // Фокус в текстовом поле — человек вот-вот наберёт: перечитывание отняло
    // бы фокус. Список в фокусе — не ввод (после смены статуса фокус
    // возвращается на него), он держит обновление, только если изменён.
    const a = document.activeElement;
    if (a && (a.tagName === "TEXTAREA" || (a.tagName === "INPUT" && !/^(checkbox|radio|button|submit|hidden)$/.test(a.type)))) return true;
    if (a && a.tagName === "SELECT" && isDirty(a)) return true;
    if (main.querySelector(".yt-pop, [data-editing]")) return true; // выбор поля или правка на месте (страница задачи)
    if (main.querySelector("details.edit[open]")) return true;
    if (main.querySelector("input.pick:checked")) return true;
    return dirtyFields().length > 0; // в какой-то форме набрано и не сохранено
  }
  setInterval(() => {
    if (document.hidden || dragging) return;
    if (typing()) {
      if (++skipped >= 2) stale(true);
      return;
    }
    refresh();
  }, 15000);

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

  // ---------- релизы ----------
  function plainForm(form) {
    const d = {};
    new FormData(form).forEach((v, k) => { d[k] = String(v).trim(); });
    d.author = OWNER;
    return d;
  }
  // Правка и удаление комментариев.
  main.addEventListener("click", (e) => {
    const ed = e.target.closest("button[data-comment-edit]");
    if (ed) {
      e.preventDefault();
      const li = ed.closest("li.entry");
      li.querySelector("form[data-form=comment-edit]").hidden = false;
      li.querySelector(".entry-text").hidden = true;
      li.querySelector("form[data-form=comment-edit] textarea").focus();
      return;
    }
    const cancel = e.target.closest("button[data-comment-cancel]");
    if (cancel) {
      e.preventDefault();
      const li = cancel.closest("li.entry");
      li.querySelector("form[data-form=comment-edit]").hidden = true;
      li.querySelector(".entry-text").hidden = false;
      return;
    }
    const ren = e.target.closest("button[data-sprint-rename]");
    if (ren) {
      e.preventDefault();
      const name = prompt("Имя спринта", ren.dataset.name);
      if (name === null || !name.trim() || name.trim() === ren.dataset.name) return;
      run(api("PATCH", "/api/sprints/" + ren.dataset.sprintRename, { name: name.trim(), author: OWNER }), "Спринт переименован");
      return;
    }
    const purge = e.target.closest("button[data-history-purge]");
    if (purge) {
      e.preventDefault();
      if (!confirm("Стереть прежние тексты комментария навсегда? Вернуть их будет нельзя — ни отсюда, ни из истории. В резервных копиях они останутся, пока те не уйдут по ротации.")) return;
      run(api("DELETE", "/api/comments/" + purge.dataset.historyPurge + "/history"), "История стёрта");
      return;
    }
    const del = e.target.closest("button[data-comment-delete]");
    if (del) {
      e.preventDefault();
      const whose = del.dataset.author === OWNER ? "свой комментарий" : "комментарий " + del.dataset.author;
      if (!confirm("Удалить " + whose + "? Текст останется в истории записи.")) return;
      run(api("DELETE", "/api/comments/" + del.dataset.commentDelete + "?" + new URLSearchParams({ author: OWNER })), "Комментарий удалён");
    }
  }, true);

  // Наблюдение и входящие.
  main.addEventListener("click", (e) => {
    const w = e.target.closest("button[data-watch]");
    if (w) {
      e.preventDefault();
      const on = w.dataset.on === "1";
      run(api("POST", "/api/tasks/" + w.dataset.watch + "/watch", { author: OWNER, watch: on }), on ? "Вы следите за задачей" : "Вы больше не следите");
      return;
    }
    const all = e.target.closest("button[data-read-all]");
    if (all) {
      e.preventDefault();
      run(api("POST", "/api/notifications/read", { author: OWNER, all: true }), "Все прочитаны");
      return;
    }
    const one = e.target.closest("button[data-read]");
    if (one) {
      e.preventDefault();
      run(api("POST", "/api/notifications/read", { author: OWNER, ids: [Number(one.dataset.read)] }), "Прочитано");
      return;
    }
    // Переход из входящих к задаче отмечает уведомление прочитанным.
    const go = e.target.closest("a[data-notif]");
    if (go && go.closest(".notif.unread")) {
      fetch("/api/notifications/read", {
        method: "POST", keepalive: true, credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ author: OWNER, ids: [Number(go.dataset.notif)] }),
      });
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
        const res = await fetch("/api/tasks/" + inp.dataset.attach + "/attachments?" + new URLSearchParams({ author: OWNER }), {
          method: "POST", body: f, credentials: "same-origin",
          headers: { "X-Filename": encodeURIComponent(f.name), "Content-Type": f.type || "application/octet-stream" },
        });
        if (!res.ok) {
          let msg = res.status + "";
          try { msg = (await res.json()).error || msg; } catch (_) {}
          throw new Error("«" + f.name + "»: " + msg);
        }
        ok++;
      }
      say("Приложено: " + ok);
    } catch (err) {
      say((ok ? "Приложено " + ok + ", дальше ошибка: " : "") + err.message, true);
    } finally {
      inp.disabled = false;
      inp.value = "";
      refresh();
    }
  });
  main.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-attach-delete]");
    if (!b) return;
    e.preventDefault();
    if (!confirm("Удалить вложение «" + b.dataset.name + "»?")) return;
    run(api("DELETE", "/api/attachments/" + b.dataset.attachDelete + "?" + new URLSearchParams({ author: OWNER })), "Вложение удалено");
  }, true);

  // Массовая правка полей выбранных: всё или ничего.
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-bulk-fields]");
    if (!f) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
    if (!ids.length) return;
    const d = plainForm(f);
    const body = { ids, author: OWNER };
    const what = [];
    if (d.assignee) { body.assignee = /^[-—]$/.test(d.assignee) ? "" : d.assignee; what.push("исполнитель: " + (body.assignee || "снять")); }
    if (d.priority) { body.priority = d.priority; what.push("приоритет " + d.priority); }
    if (d.sprint) { body.sprint = d.sprint; what.push("спринт: " + d.sprint); }
    if (d.fix_version) { body.fix_version = d.fix_version; what.push("релиз: " + d.fix_version); }
    const list = (v) => v.split(",").map((x) => x.trim()).filter(Boolean);
    if (d.add_labels) { body.add_labels = list(d.add_labels); what.push("+ " + body.add_labels.join(", ")); }
    if (d.remove_labels) { body.remove_labels = list(d.remove_labels); what.push("− " + body.remove_labels.join(", ")); }
    if (!what.length) { say("Заполните хоть одно поле", true); return; }
    if (!confirm("Изменить " + ids.length + " задач: " + what.join("; ") + "?")) return;
    run(api("POST", "/api/tasks/bulk", body).catch((err) => {
      const fl = err.data && err.data.failures;
      if (fl && fl.length) err.message = "Ничего не изменено. " + fl.map((x) => "#" + x.id + ": " + x.error).join("; ");
      throw err;
    }), "Изменено: " + ids.length);
  }, true);

  // Поиск: сохранить запрос фильтром, выбрать или удалить сохранённый.
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-filter-save]");
    if (!f) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    run(api("POST", "/api/filters", plainForm(f)).then((x) => { location.href = "/search?filter=" + x.id; return x; }), "Фильтр сохранён");
  }, true);
  main.addEventListener("change", (e) => {
    const s = e.target.closest("select[data-filter-pick]");
    if (s && s.value) location.href = "/search?filter=" + encodeURIComponent(s.value);
  });
  main.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-filter-delete]");
    if (!b) return;
    e.preventDefault();
    if (!confirm("Удалить фильтр «" + b.dataset.name + "»?")) return;
    run(api("DELETE", "/api/filters/" + b.dataset.filterDelete + "?" + new URLSearchParams({ author: OWNER })), "Фильтр удалён");
  }, true);
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-release], form[data-version-edit], form[data-version-create]");
    if (!f) return;
    e.preventDefault();
    const d = plainForm(f);
    if (f.dataset.release) {
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? " Незакрытые: " + sel.options[sel.selectedIndex].text + "." : "";
      if (!confirm("Выпустить релиз?" + what)) return;
      run(api("POST", "/api/versions/" + f.dataset.release + "/release", d), "Релиз выпущен");
    } else if (f.dataset.versionEdit) {
      run(api("PATCH", "/api/versions/" + f.dataset.versionEdit, d), "Релиз сохранён");
    } else {
      run(api("POST", "/api/projects/" + encodeURIComponent(f.dataset.versionCreate) + "/versions", d).then((v) => { f.reset(); return v; }), "Релиз заведён");
    }
  }, true);
  main.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-unrelease], button[data-version-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.unrelease) {
      run(api("POST", "/api/versions/" + b.dataset.unrelease + "/unrelease", { author: OWNER }), "Релиз снова не выпущен");
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!confirm(n ? "Релиз стоит у задач: " + n + ". С них он снимется. Удалить?" : "Удалить релиз?")) return;
    const q = new URLSearchParams({ confirm: n, author: OWNER });
    run(api("DELETE", "/api/versions/" + b.dataset.versionDelete + "?" + q), "Релиз удалён");
  }, true);

  // ---------- спринты ----------
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-sprint-start], form[data-sprint-complete], form[data-sprint-edit], form[data-sprint-create]");
    if (!f) return;
    e.preventDefault();
    const d = plainForm(f);
    if ("capacity" in d) d.capacity = d.capacity === "" ? 0 : Number(d.capacity);
    if (f.dataset.sprintStart) {
      run(api("POST", "/api/sprints/" + f.dataset.sprintStart + "/start", d), "Спринт начат");
    } else if (f.dataset.sprintComplete) {
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? " Незакрытые: " + sel.options[sel.selectedIndex].text + "." : "";
      if (!confirm("Завершить спринт?" + what)) return;
      run(api("POST", "/api/sprints/" + f.dataset.sprintComplete + "/complete", d), "Спринт завершён");
    } else if (f.dataset.sprintEdit) {
      run(api("PATCH", "/api/sprints/" + f.dataset.sprintEdit, d), "Спринт сохранён");
    } else {
      run(api("POST", "/api/sprints", d).then((s) => { f.reset(); return s; }), "Спринт запланирован");
    }
  }, true);
  main.addEventListener("click", (e) => {
    const wl = e.target.closest("button[data-worklog-delete]");
    if (wl) {
      e.preventDefault();
      if (!confirm("Удалить запись журнала работ? Её время вернётся в остаток.")) return;
      run(api("DELETE", "/api/worklog/" + wl.dataset.worklogDelete + "?" + new URLSearchParams({ author: OWNER })), "Запись удалена");
      return;
    }
    const b = e.target.closest("button[data-sprint-task], button[data-sprint-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.sprintTask) {
      run(api("PATCH", "/api/tasks/" + b.dataset.sprintTask, { sprint: "", author: OWNER }), "Задача в бэклоге");
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!confirm(n ? "В спринте задач: " + n + ". Они уйдут в бэклог. Удалить спринт?" : "Удалить спринт?")) return;
    const q = new URLSearchParams({ confirm: n, author: OWNER });
    run(api("DELETE", "/api/sprints/" + b.dataset.sprintDelete + "?" + q), "Спринт удалён");
  }, true);
  // ---------- спринт задачи: «→ Sprint N», «Add to sprint…», Undo (DOSKA-46) ----------
  // Один путь на сервере (PATCH sprint): правило «спринт ⇔ статус» там же —
  // из бэклога в спринт задача встаёт в To Do, обратно — в Backlog.
  let undoKey = null;
  function sayUndo(msg, undo) {
    say(msg);
    const b = document.createElement("button");
    b.type = "button";
    b.className = "toast-undo";
    b.textContent = "Undo";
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

  // resyncIssue — своя запись (комментарий, время, связь) сдвинула updated_at
  // задачи: открытые правки на странице задачи берут новую версию, иначе первое
  // «Save» давало бы ложный 409 «кто-то поменял» (DOSKA-55, r4 S7).
  function resyncIssue(x) { if (window.TBIssue && TBIssue.resync) TBIssue.resync(); return x; }

  // moveSprint — одна задача в спринт (sprint — номер) или из него ("").
  function moveSprint(pick, sprint, el) {
    const d = pick.dataset, id = d.pickOf;
    const done = busy(el || trigger);
    trigger = null;
    return api("PATCH", "/api/tasks/" + id, { sprint: sprint, author: OWNER }).then((t) => {
      const st = t.status !== d.pickStatus ? " (" + d.pickStatusLabel + " → " + t.status_label + ")" : "";
      const msg = sprint === "" ? d.pickHandle + " left " + d.pickSprintName + " and is back in Backlog" + st
        : d.pickHandle + " → " + t.sprint + st;
      return refresh().then(() => sayUndo(msg, () => {
        // Обратный переход статуса матрица может не разрешать (Blocked → Backlog → Blocked
        // нет): тогда возвращается только спринт, а статус ставит правило «спринт ⇔ статус».
        const back = { sprint: d.pickSprint || "", status: d.pickStatus, if_updated_at: t.updated_at, author: OWNER };
        run(api("PATCH", "/api/tasks/" + id, back).catch((e) => {
          if (e.status !== 400) throw e;
          return api("PATCH", "/api/tasks/" + id, { sprint: d.pickSprint || "", if_updated_at: t.updated_at, author: OWNER });
        }), "Undone");
      }));
    }).catch((e) => { say(e.message, true); if (e.status !== 409) return refresh(); }).finally(done);
  }

  function bulkFail(e) {
    const f = e.data && e.data.failures;
    if (f && f.length) e.message = "Nothing changed. " + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
    throw e;
  }
  function pickedIDs() { return [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value)); }

  // bulkSprint — выбранные в спринт по имени или из спринтов (backlog). Сначала пробный прогон: итог по спринтам.
  async function bulkSprint(sprint, el) {
    const ids = pickedIDs();
    if (!ids.length) return;
    const done = busy(el);
    try {
      const body = { ids, sprint, author: OWNER };
      const dry = await api("POST", "/api/tasks/bulk", { ...body, dry_run: true }).catch(bulkFail);
      const lines = (dry.sprints || []).map((s) => s.name + ": " + s.points_before + " → " + s.points_after + " SP" +
        (s.capacity != null ? ", capacity " + s.capacity : "") + (s.velocity ? ", velocity " + s.velocity : "") +
        " (" + s.tasks_before + " → " + s.tasks_after + " tasks)");
      const what = sprint === "backlog" ? "Remove " + ids.length + " from their sprints?" : "Add " + ids.length + " to " + sprint + "?";
      if (!confirm(what + (lines.length ? "\n\n" + lines.join("\n") : ""))) return;
      await api("POST", "/api/tasks/bulk", body).catch(bulkFail);
      main.querySelectorAll("input.pick:checked").forEach((c) => { c.checked = false; });
      say((sprint === "backlog" ? "Back in Backlog: " : "Added to " + sprint + ": ") + ids.length);
      await refresh();
    } catch (e) {
      say(e.message, true);
      if (e.status !== 409) await refresh();
    } finally { done(); }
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
  async function openCombo(btn) {
    closeCombo(false);
    const mode = btn.dataset.sprintPick;
    const bulk = mode === "bulk";
    // plan, plan-bulk — экран планирования (plan.js): значение — номер спринта, выбор отдаётся ему.
    const plan = mode === "plan" || mode === "plan-bulk";
    const pick = bulk || plan ? null : btn.closest(".sprint-pick");
    // Спринты общие для всех проектов (DOSKA-31): один список на всех.
    let list0;
    try {
      list0 = await api("GET", "/api/sprints");
    } catch (e) { say(e.message, true); return; }
    const seen = new Map();
    for (const s of list0.sprints || []) {
      if (s.state === "closed" || (!bulk && !plan && String(s.id) === pick.dataset.pickSprint)) continue;
      seen.set(bulk ? s.name : String(s.id), { ...s });
    }
    const all = [...seen.values()].sort((a, b) => (a.state === "active" ? 0 : 1) - (b.state === "active" ? 0 : 1) ||
      (a.start_date ? 0 : 1) - (b.start_date ? 0 : 1) || String(a.start_date || "").localeCompare(String(b.start_date || "")) || a.id - b.id);
    if (!all.length) { say("No open sprints to choose from", true); return; }

    const box = document.createElement("div");
    box.className = "combo";
    const input = document.createElement("input");
    const list = document.createElement("ul");
    list.id = "combo-list";
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", "Sprints");
    input.type = "text";
    input.placeholder = "Search sprints";
    input.autocomplete = "off";
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-label", bulk || mode === "plan-bulk" ? "Add the selected tasks to sprint" : plan ? "Add the task to sprint" : "Add " + pick.dataset.pickHandle + " to sprint");
    input.setAttribute("aria-expanded", "true");
    input.setAttribute("aria-controls", list.id);
    input.setAttribute("aria-autocomplete", "list");
    box.append(input, list);
    let opts = [], cur = -1;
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
    const draw = () => {
      const q = input.value.trim().toLowerCase();
      list.textContent = "";
      opts = [];
      for (const [state, title] of [["active", "Active"], ["planned", "Planned"]]) {
        const group = all.filter((s) => s.state === state && (!q || s.name.toLowerCase().includes(q)));
        if (!group.length) continue;
        const h = document.createElement("li");
        h.className = "combo-group";
        h.setAttribute("role", "presentation");
        h.textContent = title;
        list.append(h);
        for (const s of group) {
          const o = document.createElement("li");
          o.id = "combo-opt-" + opts.length;
          o.setAttribute("role", "option");
          o.dataset.value = bulk ? s.name : String(s.id);
          const name = document.createElement("span");
          name.textContent = s.name;
          const info = document.createElement("small");
          const dates = s.start_date || s.end_date ? ymd(s.start_date) + "–" + ymd(s.end_date) + " · " : "";
          info.textContent = dates + s.points + (s.capacity != null ? " / " + s.capacity : "") + " SP";
          o.append(name, info);
          list.append(o);
          opts.push(o);
        }
      }
      if (!opts.length) {
        const e = document.createElement("li");
        e.className = "combo-empty";
        e.setAttribute("role", "presentation");
        e.textContent = "No sprint matches";
        list.append(e);
      }
      mark(opts.length ? 0 : -1);
    };
    const choose = (o) => {
      if (!o) return;
      closeCombo(true);
      if (plan) { if (window.TB.onPlanPick) window.TB.onPlanPick(btn, o.dataset.value); }
      else if (bulk) bulkSprint(o.dataset.value, btn);
      else moveSprint(pick, o.dataset.value, btn.isConnected ? btn : null);
    };
    input.addEventListener("input", draw);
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
    document.body.append(box);
    const r = btn.getBoundingClientRect();
    box.style.left = Math.max(8, Math.min(r.left, innerWidth - box.offsetWidth - 8)) + "px";
    const below = r.bottom + 4;
    box.style.top = (below + box.offsetHeight > innerHeight && r.top > box.offsetHeight + 8 ? r.top - box.offsetHeight - 4 : below) + "px";
    draw();
    input.focus({ preventScroll: true });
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
    const q = e.target.closest("button[data-sprint-quick]");
    if (q) { e.preventDefault(); moveSprint(q.closest(".sprint-pick"), q.dataset.sprintId, q); return; }
    const rm = e.target.closest("button[data-sprint-remove]");
    if (rm) { e.preventDefault(); moveSprint(rm.closest(".sprint-pick"), "", rm); return; }
    const brm = e.target.closest("button[data-bulk-sprint-remove]");
    if (brm) { e.preventDefault(); bulkSprint("backlog", brm); }
  });
  // Клавиши s / Shift+S на выбранной строке (keys.js): «→ Sprint N» и выбор спринта.
  document.addEventListener("tb:sprint", (e) => {
    const row = e.detail.row;
    const b = row && row.querySelector(e.detail.choose ? "button[data-sprint-pick]" : "button[data-sprint-quick]");
    if (b) { remember(b); b.click(); }
    else say(e.detail.choose ? "No open sprints for this task" : "No sprint to add to: it is already in one or there are no open sprints", true);
  });

  // announceCreated — тост «Created KEY Title in Backlog / in Sprint N — Open»
  // со ссылкой на задачу и подсветка новой строки (DOSKA-61): новая задача не
  // должна «пропадать» из списка, в который смотрел владелец.
  function announceCreated(t) {
    const title = t.title.length > 60 ? t.title.slice(0, 59) + "…" : t.title;
    toast.textContent = "Created ";
    const a = document.createElement("a");
    a.href = "/browse/" + (t.key || t.id);
    a.textContent = (t.key || "#" + t.id) + " " + title;
    toast.append(a, t.sprint ? " in " + t.sprint : " in Backlog");
    toast.className = "show has-link";
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, 8000);
    const row = main.querySelector('[data-id="' + t.id + '"]');
    if (row) {
      row.classList.add("just-created");
      row.scrollIntoView({ block: "nearest" });
      setTimeout(() => row.classList.remove("just-created"), 4000);
    }
  }

  // ---------- формы ----------
  main.addEventListener("submit", (e) => {
    const form = e.target.closest("form[data-form]");
    if (!form) return;
    e.preventDefault();
    const data = formJSON(form);
    data.author = OWNER;
    const id = taskID();
    switch (form.dataset.form) {
      case "create":
        if (form.dataset.parent) data.parent = Number(form.dataset.parent);
        // Скрытые поля «+ Add card» на доске: пустые не шлём, родитель — число.
        if (data.parent === "") delete data.parent; else if (typeof data.parent === "string") data.parent = Number(data.parent);
        if (data.assignee === "") delete data.assignee;
        for (const k of ["estimate", "value"]) if (!data[k]) delete data[k];
        run(withLabels((b) => api("POST", "/api/tasks", b), data).then((t) => { form.reset(); return t; }),
          form.dataset.parent ? "Подзадача создана" : "").then((t) => { if (t && !form.dataset.parent) announceCreated(t); });
        break;
      case "edit": {
        // Только изменённые поля и updated_at, который видела форма: правка не
        // затрёт то, что агент записал, пока форма была открыта.
        const changed = changedFields(form);
        if (!Object.keys(changed).length) { say("Нечего сохранять"); break; }
        changed.author = OWNER;
        changed.if_updated_at = form.dataset.updated;
        if ("tags" in changed) changed.tags = changed.tags ? [changed.tags] : [];
        if (changed.status === "") delete changed.status;
        run(withLabels((b) => api("PATCH", "/api/tasks/" + id, b), changed), "Сохранено");
        break;
      }
      case "comment":
        run(api("POST", "/api/tasks/" + id + "/comments", data).then(resyncIssue), "Комментарий добавлен");
        break;
      case "comment-edit":
        run(api("PATCH", "/api/comments/" + form.dataset.entry, data), "Комментарий изменён");
        break;
      case "worklog":
        if (data.remaining_hours === "") delete data.remaining_hours;
        else data.remaining_hours = Number(String(data.remaining_hours).replace(",", "."));
        run(api("POST", "/api/tasks/" + id + "/worklog", data).then((w) => { form.reset(); return resyncIssue(w); }), "Время списано");
        break;
      case "link":
        data.to = String(data.to).replace("#", "").trim();
        run(api("POST", "/api/tasks/" + id + "/links", data).then(resyncIssue), "Связь добавлена");
        break;
    }
  });

  // Фильтры применяются сразу, без кнопки.
  main.addEventListener("change", (e) => {
    const f = e.target.closest("form[data-autosubmit]") || (e.target.form && e.target.form.matches("form[data-autosubmit]") ? e.target.form : null);
    if (f) { f.requestSubmit ? f.requestSubmit() : f.submit(); return; }
    const pr = e.target.closest("select[data-priority-of]");
    if (pr) {
      run(api("PATCH", "/api/tasks/" + pr.dataset.priorityOf, { priority: pr.value, author: OWNER }), "Приоритет " + pr.value);
      return;
    }
    const sel = e.target.closest("select[data-status-of]");
    if (sel) {
      run(api("PATCH", "/api/tasks/" + sel.dataset.statusOf, { status: sel.value, author: OWNER }), "Статус изменён");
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
    try { wf = await api("GET", "/api/projects/" + encodeURIComponent(sel.value || "-") + "/workflow"); }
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

  main.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.setStatus) {
      const st = b.dataset.setStatus;
      const body = { status: st, author: OWNER };
      const cat = b.dataset.category;
      if (cat === "waiting" || cat === "cancelled") {
        const why = prompt(cat === "waiting" ? "Почему стоит? (" + b.textContent.trim() + ")" : "Почему отменена?");
        if (why === null) return;
        if (why.trim()) body.comment = why.trim();
      }
      run(api("PATCH", "/api/tasks/" + taskID(), body), "Статус изменён");
    } else if (b.dataset.unlink) {
      const q = new URLSearchParams({ type: b.dataset.unlink, to: b.dataset.to, author: OWNER });
      run(api("DELETE", "/api/tasks/" + taskID() + "/links?" + q), "Связь снята");
    } else if (b.dataset.move) {
      const row = b.closest("li.row");
      const sib = b.dataset.move === "up" ? prevRow(row) : nextRow(row);
      if (!sib) return;
      const body = { author: OWNER };
      body[b.dataset.move === "up" ? "before" : "after"] = Number(sib.dataset.id);
      run(api("POST", "/api/tasks/" + row.dataset.id + "/move", body));
    } else if (b.dataset.bulkStatus || b.hasAttribute("data-bulk-apply")) {
      const v = b.dataset.bulkStatus || main.querySelector("[data-bulk-select]").value;
      const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
      if (!ids.length) return;
      const [kind, key] = v.split(":");
      const body = { ids, author: OWNER };
      body[kind === "category" ? "category" : "status"] = key;
      run(api("POST", "/api/tasks/bulk", body).catch((e) => {
        const f = e.data && e.data.failures;
        if (f && f.length) e.message = "Ничего не изменено. " + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
        throw e;
      }), "Изменено: " + ids.length);
    }
  });

  // Общее для скриптов отдельных страниц (issue.js): тот же API, тот же
  // индикатор и перечитывание, то же правило про несохранённый ввод.
  window.TB = { api, run, refresh, say, sayUndo, withLabels, owner: OWNER, hooks };

  function prevRow(r) { let p = r.previousElementSibling; while (p && !p.matches("li.row")) p = p.previousElementSibling; return p; }
  function nextRow(r) { let n = r.nextElementSibling; while (n && !n.matches("li.row")) n = n.nextElementSibling; return n; }

  function updateBulk() {
    const bar = main.querySelector("[data-bulk]");
    if (!bar) return;
    const n = main.querySelectorAll("input.pick:checked").length;
    bar.hidden = n === 0;
    let pts = 0;
    for (const c of main.querySelectorAll("input.pick:checked")) pts += Number((c.closest("[data-points]") || { dataset: {} }).dataset.points) || 0;
    bar.querySelector("[data-bulk-count]").textContent = n + " selected" + (pts ? " · " + pts + " SP" : "");
    const sp = bar.querySelector("[data-sprint-pick=bulk]");
    if (sp) sp.textContent = "Add " + n + " to sprint ▾";
  }

  // ---------- перетаскивание ----------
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
  main.addEventListener("dragover", (e) => {
    if (!dragging) return;
    const col = e.target.closest("[data-drop-status], [data-drop-cat]");
    const row = e.target.closest("ol.ranked li.row");
    if (col && dragging.matches(".card") && dropTarget(dragging, col)) {
      e.preventDefault();
      main.querySelectorAll(".drop-col").forEach((x) => x !== col && x.classList.remove("drop-col"));
      col.classList.add("drop-col");
    } else if (row && dragging.matches("li.row") && row !== dragging) {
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
      if (st) run(api("PATCH", "/api/tasks/" + id, { status: st, author: OWNER }), "Статус изменён");
    } else if (row && row !== dragging) {
      const after = row.classList.contains("drop-after");
      const body = { author: OWNER };
      body[after ? "after" : "before"] = Number(row.dataset.id);
      run(api("POST", "/api/tasks/" + id + "/move", body));
    }
  });
})();
