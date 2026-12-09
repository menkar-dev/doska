// Панель сохранённых поисков на /search: последние 5 запросов в localStorage
// (на сервер не уходят) и стрелки по пунктам. Фильтры и счётчики рисует сервер.
(() => {
  "use strict";
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-ss-side]")) return;
  const MAX = 5;
  // Ключ по пользователю: на общем браузере чужие запросы (и имена скрытых проектов) не показываем.
  const KEY = "tb.saved.recent." + (document.body.dataset.owner || "");
  // #main подменяется целиком при автообновлении: ссылки на узлы не держим, слушатели — на main.
  const side = () => main.querySelector("[data-ss-side]");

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

  // #main подменяется автообновлением: «Recent» рисуем заново.
  TB.hooks.push({ save() { return null; }, restore() { render(); } });
})();
