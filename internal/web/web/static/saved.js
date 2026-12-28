// на сервер не уходят
(() => {
  "use strict";
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-ss-side]")) return;
  const MAX = 5;
  // ключ по пользователю: на общем браузере чужие запросы (и имена скрытых проектов) не показываем
  const KEY = "tb.saved.recent." + (document.body.dataset.me || "");
  // #main подменяется: ссылки на узлы не держим
  const side = () => main.querySelector("[data-ss-side]");

  const load = () => {
    try { const v = JSON.parse(localStorage.getItem(KEY) || "[]"); return Array.isArray(v) ? v.filter((x) => typeof x === "string" && x).slice(0, MAX) : []; } catch (_) { return []; }
  };
  const store = (list) => { try { localStorage.setItem(KEY, JSON.stringify(list)); } catch (_) { /* приватный режим */ } };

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

  main.addEventListener("keydown", (e) => {
    const a = e.target.closest("[data-ss-side] [data-ss-item]");
    if (!a || e.altKey || e.ctrlKey || e.metaKey || !["ArrowDown", "ArrowUp", "Home", "End"].includes(e.key)) return;
    const items = [...side().querySelectorAll("[data-ss-item]")];
    const i = items.indexOf(a);
    const to = { ArrowDown: items[i + 1], ArrowUp: items[i - 1], Home: items[0], End: items[items.length - 1] }[e.key];
    e.preventDefault();
    if (to) to.focus();
  });

  // «Recent» рисуем заново
  TB.hooks.push({ save() { return null; }, restore() { render(); } });
})();
