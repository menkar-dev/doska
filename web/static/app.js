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

  // refresh перечитывает текущую страницу и подменяет #main.
  async function refresh() {
    const r = await fetch(location.href, { cache: "no-store" });
    if (!r.ok) return;
    const doc = new DOMParser().parseFromString(await r.text(), "text/html");
    const fresh = doc.getElementById("main");
    if (!fresh) return;
    const open = [...main.querySelectorAll("details[open]")].map((d) => d.className);
    main.innerHTML = fresh.innerHTML;
    open.forEach((c) => { const d = c && main.querySelector("details." + c.split(" ")[0]); if (d) d.open = true; });
    document.title = doc.title;
  }

  // run показывает итог и перечитывает страницу. При конфликте (409) — не
  // перечитывает: иначе пропал бы набранный в форме текст, а он ещё нужен.
  function run(p, ok) {
    return p.then((res) => { if (ok) say(ok); return refresh().then(() => res); })
      .catch((e) => { say(e.message, true); if (e.status !== 409) refresh(); });
  }

  // Автообновление раз в 15 с — только когда пользователь ничего не набирает,
  // не тащит карточку и ничего не выбрал: иначе обновление съело бы ввод.
  setInterval(() => {
    if (document.hidden || dragging) return;
    const a = document.activeElement;
    if (a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName) && a.type !== "checkbox") return;
    if (main.querySelector("details.edit[open], details.quick[open] input:not(:placeholder-shown), textarea:not(:placeholder-shown)")) return;
    if (main.querySelector("input.pick:checked")) return;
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
      if (el.tagName === "SELECT") changed = [...el.options].some((o) => o.selected !== o.defaultSelected);
      else if (el.type === "checkbox" || el.type === "radio") changed = el.checked !== el.defaultChecked;
      else changed = el.value !== el.defaultValue;
      if (changed) out[el.name] = typeof el.value === "string" ? el.value.trim() : el.value;
    }
    return out;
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
        for (const k of ["estimate", "value"]) if (!data[k]) delete data[k];
        run(api("POST", "/api/tasks", data).then((t) => { form.reset(); return t; }),
          form.dataset.parent ? "Подзадача создана" : "Создана, лежит в бэклоге");
        break;
      case "edit": {
        // Только изменённые поля и updated_at, который видела форма: правка не
        // затрёт то, что агент записал, пока форма была открыта.
        const changed = changedFields(form);
        if (!Object.keys(changed).length) { say("Нечего сохранять"); break; }
        changed.author = OWNER;
        changed.if_updated_at = form.dataset.updated;
        if ("tags" in changed) changed.tags = changed.tags ? [changed.tags] : [];
        run(api("PATCH", "/api/tasks/" + id, changed), "Сохранено");
        break;
      }
      case "comment":
        run(api("POST", "/api/tasks/" + id + "/comments", data), "Комментарий добавлен");
        break;
      case "link":
        data.to = Number(String(data.to).replace("#", ""));
        run(api("POST", "/api/tasks/" + id + "/links", data), "Связь добавлена");
        break;
    }
  });

  // Фильтры применяются сразу, без кнопки.
  main.addEventListener("change", (e) => {
    const f = e.target.closest("form[data-autosubmit]");
    if (f) { f.requestSubmit ? f.requestSubmit() : f.submit(); return; }
    const sel = e.target.closest("select[data-status-of]");
    if (sel) {
      run(api("PATCH", "/api/tasks/" + sel.dataset.statusOf, { status: sel.value, author: OWNER }), "Статус изменён");
      return;
    }
    if (e.target.matches("input.pick")) updateBulk();
  });

  main.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.setStatus) {
      const st = b.dataset.setStatus;
      const body = { status: st, author: OWNER };
      if (st === "blocked" || st === "cancelled") {
        const why = prompt(st === "blocked" ? "Почему заблокирована?" : "Почему отменена?");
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
      const st = b.dataset.bulkStatus || main.querySelector("[data-bulk-select]").value;
      const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
      if (!ids.length) return;
      run(api("POST", "/api/tasks/bulk", { ids, status: st, author: OWNER }), "Изменено: " + ids.length);
    }
  });

  function prevRow(r) { let p = r.previousElementSibling; while (p && !p.matches("li.row")) p = p.previousElementSibling; return p; }
  function nextRow(r) { let n = r.nextElementSibling; while (n && !n.matches("li.row")) n = n.nextElementSibling; return n; }

  function updateBulk() {
    const bar = main.querySelector("[data-bulk]");
    if (!bar) return;
    const n = main.querySelectorAll("input.pick:checked").length;
    bar.hidden = n === 0;
    bar.querySelector("[data-bulk-count]").textContent = "Выбрано: " + n;
  }

  // ---------- перетаскивание ----------
  // Доска: карточку в колонку — смена статуса. Бэклог: строку на строку — новый ранг.
  main.addEventListener("dragstart", (e) => {
    const el = e.target.closest("[draggable=true][data-id]");
    if (!el) return;
    dragging = el;
    el.classList.add("dragging");
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", el.dataset.id);
  });
  main.addEventListener("dragend", () => {
    if (dragging) dragging.classList.remove("dragging");
    dragging = null;
    main.querySelectorAll(".drop-before, .drop-after, .drop-col").forEach((x) => x.classList.remove("drop-before", "drop-after", "drop-col"));
  });
  main.addEventListener("dragover", (e) => {
    if (!dragging) return;
    const col = e.target.closest("[data-drop-status]");
    const row = e.target.closest("ol.ranked li.row");
    if (col && dragging.matches(".card")) {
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
    const col = e.target.closest("[data-drop-status]");
    const row = e.target.closest("ol.ranked li.row");
    if (col && dragging.matches(".card")) {
      if (col.dataset.dropStatus !== dragging.closest("[data-drop-status]").dataset.dropStatus) {
        run(api("PATCH", "/api/tasks/" + id, { status: col.dataset.dropStatus, author: OWNER }), "Статус изменён");
      }
    } else if (row && row !== dragging) {
      const after = row.classList.contains("drop-after");
      const body = { author: OWNER };
      body[after ? "after" : "before"] = Number(row.dataset.id);
      run(api("POST", "/api/tasks/" + id + "/move", body));
    }
  });
})();
