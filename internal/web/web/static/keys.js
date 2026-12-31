(() => {
  // ключи js.go.*, js.help.*
  const GO = {
    d: "/dashboard", b: "/", l: "/backlog", s: "/sprints", r: "/releases", f: "/search", o: "/reports",
    m: "/roadmap", a: "/activity", t: "/status", n: "/sprints/plan", i: "/inbox", p: "/settings",
  };
  // Справка повторяет обработчики: планирование `g n`, a/Shift+A только там, Shift+x в списках и планировании. " / " — равноправные клавиши, " | " — «или».
  const HELP = [
    ["general", [
      ["?", "help"], ["/", "search"], ["Esc", "close"],
      ["Ctrl+Alt+J", "cmd_open"], ["Ctrl+Alt+K", "cmd_last"], ["Ctrl+Z", "undo"],
    ]],
    ["lists", [
      ["j / k", "move"], ["Enter | o", "open"], ["n", "new"],
      ["e", "edit"], ["c", "comment"], ["w", "watch"], ["s", "sprint"], ["Shift+S", "sprint_pick"],
      ["x", "select"], ["Shift+X", "select_range"], ["z", "grp_fold"], ["a / Shift+A", "plan_add"], ["Delete", "plan_remove"],
    ]],
    ["board", [["Ctrl+M", "assign_me"]]],
    ["command", [
      ["Ctrl+Enter", "cmd_apply"], ["Tab", "suggest_tab"], ["Ctrl+Space", "suggest_ask"],
      ["↑ / ↓", "suggest_move"], ["Esc", "cmd_esc"],
    ]],
    ["jql", [
      ["Ctrl+Space", "suggest_ask"], ["↑ / ↓", "suggest_move"], ["Tab", "suggest_tab"],
      ["Enter", "jql_enter"], ["Esc", "jql_esc"],
    ]],
  ];
  // без права писать клавиши правки и их справка скрыты
  const RO = document.body.classList.contains("ro");
  const WRITES = new Set(["cmd_open", "cmd_last", "undo", "new", "edit", "comment", "watch", "sprint", "sprint_pick",
    "select", "select_range", "plan_add", "plan_remove", "assign_me"]);
  if (!document.querySelector('header.top a[href="/settings"]')) delete GO.p;
  let pendingG = 0;
  let cur = -1;

  // по e.code: на русской раскладке «о» — та же клавиша, что «j»
  function keyOf(e) {
    const m = /^Key([A-Z])$/.exec(e.code || "");
    if (m) return m[1].toLowerCase();
    if (e.code === "Slash") return e.shiftKey ? "?" : "/";
    return e.key;
  }

  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  const withProject = (path) => {
    const p = new URLSearchParams(location.search).get("project");
    return p && /^\/(sprints|releases|reports|roadmap|activity|status)$/.test(path) ? path + "?project=" + encodeURIComponent(p) : path;
  };

  function items() {
    // не по ключам панели бэклога и дорожек
    const sel = document.querySelector("#main [data-simple]") ? "#main .scard .stitle" : document.querySelector("#main .board") ? "#main .board .card a.tid" : "#main a.tid";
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
    HELP.forEach(([sec, all]) => {
      const rows = RO ? all.filter(([, w]) => sec !== "command" && !WRITES.has(w)) : all;
      if (!rows.length) return;
      section(t("js.keys.sec." + sec)); rows.forEach(([k, w]) => row(k, t("js.help." + w)));
    });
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
    // AltGr бывает без ctrlKey/altKey, только AltGraph
    if (e.getModifierState && e.getModifierState("AltGraph")) return;
    if (e.key === "Escape") {
      help(false);
      if (typing(e.target)) e.target.blur();
      document.querySelectorAll(".kb-cur").forEach((el) => el.classList.remove("kb-cur"));
      cur = -1;
      return;
    }
    if (typing(e.target)) return;
    // the card window covers the board: its keys are not for what is underneath
    if (document.querySelector("#main [data-cardwin]") && keyOf(e) !== "?") return;
    // на ссылке, кнопке и раскрывашке Enter и пробел — их собственные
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
        const q = document.querySelector("header form.search input, header .sb-find input[type=search]");
        if (q) {
          e.preventDefault();
          q.closest("header").classList.add("finding"); // on a phone it is hidden until then
          q.focus();
          q.select();
        }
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
        if (document.querySelector("dialog[open]")) return;
        const b = document.querySelector("#main [data-new=issue]:not([data-parent]):not([data-in-sprint]):not([data-type])");
        if (RO) return;
        if (b) { e.preventDefault(); b.click(); return; }
        // a simple board has a field in the column instead of a dialog
        const open = document.querySelector("#main [data-comp] textarea"), here = document.querySelector("#main [data-add-here]");
        if (open || here) {
          e.preventDefault();
          if (open) open.focus(); else here.click();
          return;
        }
        // у подзадачи — ещё одна в том же родителе
        const a = document.querySelector("#main article.yt-issue");
        const add = a && a.querySelector(".yt-add-btn[data-new=issue]"), top = document.querySelector("header.top [data-new=issue]");
        if (add) { e.preventDefault(); add.click(); }
        else if (window.TB && a && a.dataset.siblingOf && !a.hasAttribute("data-readonly")) {
          e.preventDefault();
          window.TB.creators.issue({ dataset: { project: a.dataset.project, parent: a.dataset.siblingOf, parentLabel: a.dataset.siblingLabel, parentType: a.dataset.siblingType, type: (document.body.dataset.subTypes || "").split(" ")[0] } });
        }
        else if (top) { e.preventDefault(); top.click(); }
        return;
      }
      case "e": {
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
        const row = cur >= 0 ? document.querySelector(".kb-cur") : document.querySelector("#main .card-head.big, #main .yt-ihead");
        if (!row || RO) return;
        e.preventDefault();
        document.dispatchEvent(new CustomEvent("tb:sprint", { detail: { row, choose: e.shiftKey } }));
        return;
      }
      case "x": {
        // на доске и в планировании у x свои обработчики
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
