// Сохранённые поиски слева от списка (/search, DOSKA-69): последние 5 запросов
// в localStorage (на сервер не уходят), кнопка «Save search» у строки запроса,
// стрелки по пунктам панели. Список фильтров и счётчики рисует сервер.
(() => {
  "use strict";
  const T = window.t; // сообщения каталога (i18n.js)
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-ss-side]")) return;
  const KEY = "tb.saved.recent";
  const MAX = 5;
  const OWNER = document.body.dataset.owner || "";
  // #main подменяется целиком при автообновлении: ссылки на узлы не держим, слушатели — на main.
  const side = () => main.querySelector("[data-ss-side]");
  const form = () => main.querySelector("form[data-ss-save]");
  const jqlBox = () => document.getElementById("jql");

  const load = () => {
    try { const v = JSON.parse(localStorage.getItem(KEY) || "[]"); return Array.isArray(v) ? v.filter((x) => typeof x === "string" && x).slice(0, MAX) : []; } catch (_) { return []; }
  };
  const store = (list) => { try { localStorage.setItem(KEY, JSON.stringify(list)); } catch (_) { /* приватный режим */ } };

  // Запрос, который страница только что выполнила успешно, встаёт первым; повтор не плодит дубли.
  const cur = side().dataset.ssJql;
  let recent = load();
  if (cur) {
    recent = [cur, ...recent.filter((x) => x !== cur)].slice(0, MAX);
    store(recent);
  }

  function render() {
    const sd = side();
    if (!sd) return;
    const ul = sd.querySelector("[data-ss-recent]");
    const none = sd.querySelector("[data-ss-recent-empty]");
    ul.replaceChildren(...recent.map((q) => {
      const li = document.createElement("li");
      const a = document.createElement("a");
      a.href = "/search?jql=" + encodeURIComponent(q);
      a.title = q;
      a.dataset.ssItem = "";
      if (q === cur) a.className = "on";
      const ic = document.createElement("span");
      ic.className = "muted";
      ic.setAttribute("aria-hidden", "true");
      ic.textContent = "⟲";
      const nm = document.createElement("span");
      nm.className = "nm";
      nm.textContent = q;
      a.append(ic, nm);
      li.append(a);
      return li;
    }));
    none.hidden = recent.length > 0;
  }
  render();

  // «Save search»: форма с именем над строкой запроса (она нужна и на узком экране, где панели нет).
  function show(on, focusBack) {
    const f = form(), open = main.querySelector("[data-ss-open]");
    f.hidden = !on;
    open.setAttribute("aria-expanded", String(on));
    f.querySelector("[data-ss-err]").textContent = "";
    if (on) f.elements.name.focus(); else if (focusBack) open.focus();
  }
  main.addEventListener("click", (e) => {
    if (e.target.closest("[data-ss-open]")) {
      const f = form();
      if (f.hidden && !jqlBox().value.trim()) { jqlBox().focus(); return; }
      show(f.hidden, true);
    } else if (e.target.closest("[data-ss-cancel]")) {
      show(false, true);
    }
  });
  main.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && e.target.closest("form[data-ss-save]")) { e.preventDefault(); show(false, true); }
  });
  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-ss-save]");
    if (!f) return;
    e.preventDefault();
    const err = f.querySelector("[data-ss-err]");
    const jql = jqlBox().value.trim();
    if (!jql) { err.textContent = T("js.saved.empty_query"); return; }
    err.textContent = "";
    try {
      const r = await fetch("/api/filters", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: f.elements.name.value, jql, author: OWNER }) });
      const d = await r.json().catch(() => ({}));
      if (r.status === 401) { location.href = "/login?next=" + encodeURIComponent(location.pathname + location.search); return; }
      if (!r.ok) { err.textContent = d.error || T("js.saved.failed"); return; }
      location.href = "/search?filter=" + d.id;
    } catch (_) {
      err.textContent = T("js.saved.failed");
    }
  });

  // Стрелки вверх/вниз ходят по пунктам панели, Home/End — к краям; Tab, как обычно, — по ссылкам.
  main.addEventListener("keydown", (e) => {
    const a = e.target.closest("[data-ss-side] [data-ss-item]");
    if (!a || e.altKey || e.ctrlKey || e.metaKey || !["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
    const items = [...side().querySelectorAll("[data-ss-item]")];
    const i = items.indexOf(a);
    const to = { ArrowDown: items[i + 1], ArrowUp: items[i - 1], Home: items[0], End: items[items.length - 1] }[e.key];
    e.preventDefault();
    if (to) to.focus();
  });

  // Автообновление страницы подменяет #main: форму «Save search» оставляем открытой, как была.
  TB.hooks.push({
    save() { const f = form(); return f && !f.hidden ? { name: f.elements.name.value, focus: f.contains(document.activeElement) } : null; },
    restore(st) {
      render();
      if (!st || !form()) return;
      const f = form();
      f.hidden = false;
      main.querySelector("[data-ss-open]").setAttribute("aria-expanded", "true");
      f.elements.name.value = st.name;
      if (st.focus) f.elements.name.focus();
    },
  });
})();
