// Горячие клавиши (Э3.4). В полях ввода не срабатывают; ? — подсказка.
(() => {
  // Названия и описания — ключи каталога (js.go.*, js.help.*), см. i18n.js.
  const GO = {
    d: "/dashboard", b: "/", l: "/backlog", s: "/sprints", r: "/releases", f: "/search", o: "/reports",
    m: "/roadmap", a: "/activity", t: "/status", n: "/sprints/plan", i: "/inbox", p: "/settings",
  };
  // Справка (DOSKA-73, K1) собрана по коду, не по спеке §4.5: каждая строка — клавиша, которую
  // реально слушает один из файлов (в скобках — какой). Расхождения со спекой:
  //  - спека: `g p` — планирование; в коде планирование — `g n`, а `g p` — «Проекты и процессы» (GO выше);
  //  - спека: `a`/`Shift+A` ещё и на странице задачи; в коде они только в планировании (plan.js), на
  //    странице задачи спринт выбирают `s`/`Shift+S` (tb:sprint, keys.js);
  //  - спека: Shift+x — диапазон на доске; в коде диапазон только в списках и планировании (board.js
  //    Shift не читает), Shift+щелчок на доске — тоже обычный щелчок;
  //  - спека: «Esc — снять выбор» везде; в коде Esc снимает выбор на доске, в планировании и в списке (board.js, plan.js, list.js);
  //  - спека: Ctrl+Enter — «применить» только в окне команды; в коде он ещё сохраняет поле на месте и комментарий (issue.js);
  //  - в спеке нет, в коде есть: Ctrl+M и Ctrl+Shift+Backspace на доске, Alt+Home в выпадающем выборе (app.js).
  // В «клавишах» " / " — запятая между равноправными клавишами, " | " — слово «или» (js.keys.or).
  // Раздел — [ключ заголовка js.keys.sec.*, [[клавиши, ключ js.help.*], ...]].
  const HELP = [
    ["general", [
      ["?", "help"], ["/", "search"], ["Esc", "close"],
      ["Ctrl+Alt+J", "cmd_open"], ["Ctrl+Alt+K", "cmd_last"], ["Ctrl+Z", "undo"],
    ]],
    ["lists", [
      ["j / k", "move"], ["Enter | o", "open"], ["n", "new"],
      ["e", "edit"], ["c", "comment"], ["w", "watch"], ["s", "sprint"], ["Shift+S", "sprint_pick"],
      ["x", "select"], ["Shift+X", "select_range"], ["a / Shift+A", "plan_add"], ["Delete", "plan_remove"],
    ]],
    ["board", [["Ctrl+M", "assign_me"], ["Ctrl+Shift+Backspace", "backlog_toggle"]]],
    ["command", [
      ["Ctrl+Enter", "cmd_apply"], ["Tab", "suggest_tab"], ["Ctrl+Space", "suggest_ask"],
      ["↑ / ↓", "suggest_move"], ["Esc", "cmd_esc"],
    ]],
    ["jql", [
      ["Ctrl+Space", "suggest_ask"], ["↑ / ↓", "suggest_move"], ["Tab", "suggest_tab"],
      ["Enter", "jql_enter"], ["Esc", "jql_esc"],
    ]],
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
    el.setAttribute("aria-label", t("js.keys.title"));
    const box = document.createElement("div");
    box.className = "box";
    const h = document.createElement("h3");
    h.textContent = t("js.keys.title");
    box.append(h);
    const table = document.createElement("table");
    const row = (keys, what) => {
      const tr = table.insertRow();
      const k = tr.insertCell();
      keys.split(/( \/ | \| )/).forEach((part) => {
        if (part === " / ") { k.append(part); return; }
        if (part === " | ") { k.append(" " + t("js.keys.or") + " "); return; }
        const kbd = document.createElement("kbd");
        kbd.textContent = part;
        k.append(kbd);
      });
      tr.insertCell().textContent = what;
    };
    const section = (title) => {
      const th = table.createTBody().insertRow().insertCell();
      th.colSpan = 2;
      th.className = "sec";
      th.textContent = title;
    };
    HELP.forEach(([sec, rows]) => { section(t("js.keys.sec." + sec)); rows.forEach(([k, w]) => row(k, t("js.help." + w))); });
    section(t("js.keys.sec.go"));
    Object.keys(GO).forEach((k) => row("g " + k, t("js.go." + k)));
    box.append(table);
    const close = document.createElement("p");
    close.className = "muted small";
    close.textContent = t("js.keys.close");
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
    // AltGr: на части раскладок (и ОС) он приходит без ctrlKey/altKey, только как AltGraph, и набирает символ
    // — клавишей страницы это не считаем (то же в command.js).
    if (e.getModifierState && e.getModifierState("AltGraph")) return;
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
      if (go) { e.preventDefault(); location.href = withProject(go); }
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
