// Горячие клавиши (Э3.4). В полях ввода не срабатывают; ? — подсказка.
(() => {
  const GO = {
    d: ["/dashboard", "Дашборд"], b: ["/", "Доска"], l: ["/backlog", "Бэклог"], s: ["/sprints", "Спринты"],
    r: ["/releases", "Релизы"], f: ["/search", "Поиск (JQL)"], o: ["/reports", "Отчёты"], m: ["/roadmap", "Роадмап"],
    a: ["/activity", "Активность"], t: ["/status", "Status"], n: ["/sprints/plan", "Sprint planning"], i: ["/inbox", "Входящие"], p: ["/settings", "Проекты и процессы"],
  };
  const HELP = [
    ["?", "эта подсказка"], ["/", "поиск в шапке"], ["j / k", "следующая / предыдущая задача в списке"],
    ["Enter или o", "открыть выбранную"], ["n", "новая задача (где есть форма)"],
    ["e", "issue page: edit the summary in place (Tab — description, Ctrl+Enter — save)"], ["c", "на странице задачи: комментарий"],
    ["w", "на странице задачи: следить / не следить"], ["s", "add the selected task to the current sprint"], ["Shift+S", "choose a sprint for the selected task"], ["x", "lists, board, sprint planning: select the row under the cursor (Shift+X or Shift+click — range)"], ["a / Shift+A", "sprint planning: add to the shown sprint / choose a sprint"], ["Delete", "sprint planning: back to Backlog"], ["Esc", "закрыть, снять выбор"],
  ];
  let pendingG = 0;
  let cur = -1;

  // keyOf — клавиша по физическому месту (e.code): на русской раскладке «о»
  // — это та же клавиша, что «j», и сочетания работают без переключения.
  // Синтетические события без code — по e.key.
  function keyOf(e) {
    const m = /^Key([A-Z])$/.exec(e.code || "");
    if (m) return m[1].toLowerCase();
    if (e.code === "Slash") return e.shiftKey ? "?" : "/";
    return e.key;
  }

  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  // Проект из адреса сохраняется при переходе: g r на странице проекта — его релизы.
  const withProject = (path) => {
    const p = new URLSearchParams(location.search).get("project");
    return p && /^\/(sprints|releases|reports|roadmap|activity|status)$/.test(path) ? path + "?project=" + encodeURIComponent(p) : path;
  };

  function items() {
    // На доске курсор ходит по карточкам, а не по ключам панели бэклога и дорожек.
    const sel = document.querySelector("#main .board") ? "#main .board .card a.tid" : "#main a.tid";
    return [...document.querySelectorAll(sel)].filter((a) => a.offsetParent !== null);
  }
  function mark(i) {
    const list = items();
    if (!list.length) return;
    cur = Math.max(0, Math.min(list.length - 1, i));
    document.querySelectorAll(".kb-cur").forEach((el) => el.classList.remove("kb-cur"));
    const box = list[cur].closest(".card, li, tr") || list[cur];
    box.classList.add("kb-cur");
    box.scrollIntoView({ block: "nearest" });
  }

  function help(show) {
    let el = document.getElementById("keys-help");
    if (el) { el.remove(); if (show !== true) return; }
    if (show === false) return;
    el = document.createElement("div");
    el.id = "keys-help";
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-label", "Горячие клавиши");
    const box = document.createElement("div");
    box.className = "box";
    const h = document.createElement("h3");
    h.textContent = "Горячие клавиши";
    box.append(h);
    const table = document.createElement("table");
    const row = (keys, what) => {
      const tr = table.insertRow();
      const k = tr.insertCell();
      keys.split(/( \/ | или )/).forEach((part) => {
        if (part === " / " || part === " или ") { k.append(part); return; }
        const kbd = document.createElement("kbd");
        kbd.textContent = part;
        k.append(kbd);
      });
      tr.insertCell().textContent = what;
    };
    HELP.forEach(([k, w]) => row(k, w));
    Object.entries(GO).forEach(([k, [, name]]) => row("g " + k, name));
    box.append(table);
    const close = document.createElement("p");
    close.className = "muted small";
    close.textContent = "Esc или ? — закрыть";
    box.append(close);
    el.append(box);
    el.addEventListener("click", (e) => { if (e.target === el) el.remove(); });
    document.body.append(el);
  }

  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-keys-help]")) { e.preventDefault(); help(); }
  });

  document.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return;
    if (e.key === "Escape") {
      help(false);
      if (typing(e.target)) e.target.blur();
      document.querySelectorAll(".kb-cur").forEach((el) => el.classList.remove("kb-cur"));
      cur = -1;
      return;
    }
    if (typing(e.target)) return;
    // На ссылке, кнопке или раскрывашке Enter и пробел — их собственные:
    // не перехватываем ничего, пока фокус на них.
    if (e.target.closest && e.target.closest("a, button, summary")) return;
    const key = keyOf(e);
    if (pendingG && Date.now() - pendingG < 1500) {
      pendingG = 0;
      const go = GO[key];
      if (go) { e.preventDefault(); location.href = withProject(go[0]); }
      return;
    }
    pendingG = 0;
    const list = () => items();
    switch (key) {
      case "?": e.preventDefault(); help(); return;
      case "g": pendingG = Date.now(); return;
      case "/": {
        const q = document.querySelector("header form.search input");
        if (q) { e.preventDefault(); q.focus(); q.select(); }
        return;
      }
      case "j": e.preventDefault(); mark(cur + 1); return;
      case "k": e.preventDefault(); mark(cur < 0 ? 0 : cur - 1); return;
      case "Enter": case "o": {
        const l = list();
        if (cur >= 0 && l[cur]) { e.preventDefault(); location.href = l[cur].href; }
        return;
      }
      case "n": {
        const t = document.querySelector("form[data-form=create] input[name=title]");
        if (t) {
          e.preventDefault();
          const d = t.closest("details");
          if (d) d.open = true;
          t.focus();
        }
        return;
      }
      case "e": {
        // Страница задачи: заголовок правится на месте (DOSKA-55).
        const t = document.querySelector("#main [data-inline=title]:not([data-editing])");
        if (t) { e.preventDefault(); t.click(); return; }
        const d = document.querySelector("details.edit");
        if (d) { e.preventDefault(); d.open = true; const t = d.querySelector("input[name=title]"); if (t) t.focus(); }
        return;
      }
      case "c": {
        const t = document.querySelector("form[data-form=comment] textarea");
        if (t) { e.preventDefault(); t.focus(); }
        return;
      }
      case "s": {
        // s — «→ Sprint N» выбранной строки, Shift+S — выбор спринта (DOSKA-46);
        // на странице задачи — её собственные кнопки.
        const row = cur >= 0 ? document.querySelector(".kb-cur") : document.querySelector("#main .card-head.big, #main .yt-ihead");
        if (!row) return;
        e.preventDefault();
        document.dispatchEvent(new CustomEvent("tb:sprint", { detail: { row, choose: e.shiftKey } }));
        return;
      }
      case "x": {
        // Список задач (DOSKA-66): отметить строку под курсором, Shift — диапазон от прошлой.
        // На доске и в планировании у x свои обработчики (board.js, plan.js).
        const box = cur >= 0 ? document.querySelector("#main .yt-tbl tr.kb-cur input.pick:not(:disabled)") : null;
        if (box) { e.preventDefault(); box.dispatchEvent(new MouseEvent("click", { bubbles: true, shiftKey: e.shiftKey })); }
        return;
      }
      case "w": {
        const b = document.querySelector("button[data-watch]");
        if (b) { e.preventDefault(); b.click(); }
        return;
      }
    }
  });
})();
