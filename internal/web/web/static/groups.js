// Группы списков: сворачивание заголовком и «развернуть/свернуть все». Свёрнутые
// хранятся в localStorage под страницей и режимом, чтобы «none» эпиков не гасил «none» исполнителей.
(() => {
  const page = document.querySelector("[data-groups]");
  if (!page) return;
  const store = "tb.groups." + page.dataset.groups;
  const mode = (document.querySelector("[data-group-current]") || {}).dataset?.groupCurrent || "none";
  if (mode === "none") return;
  // Каждый раз заново: refresh подменяет #main, прежние узлы отцеплены.
  const groups = () => [...document.querySelectorAll("[data-group]")];
  const id = (g) => mode + "/" + g.dataset.group;
  const load = () => { try { return new Set(JSON.parse(localStorage.getItem(store) || "[]")); } catch (e) { return new Set(); } };
  const save = (set) => { try { localStorage.setItem(store, JSON.stringify([...set])); } catch (e) { /* хранилище недоступно */ } };

  const apply = (g, collapsed) => {
    g.classList.toggle("collapsed", collapsed);
    // Свёрнутое не должно оставаться выбранным: массовое действие задело бы невидимые задачи.
    if (collapsed) for (const c of g.querySelectorAll("input.pick:checked")) { c.checked = false; c.dispatchEvent(new Event("change", { bubbles: true })); }
    const b = g.querySelector("[data-group-toggle]");
    if (b) b.setAttribute("aria-expanded", String(!collapsed));
  };
  let n = 0;
  const setup = () => {
    const off = load();
    for (const g of groups()) {
      const body = g.querySelector(".grp-body") || g;
      if (!body.id) body.id = "grp-body-" + ++n;
      const b = g.querySelector("[data-group-toggle]");
      if (b) b.setAttribute("aria-controls", body.id);
      apply(g, off.has(id(g)));
    }
  };
  setup();
  // Серверная разметка после refresh приходит развёрнутой — свёртку возвращаем из хранилища.
  if (window.TB && window.TB.hooks) window.TB.hooks.push({ save: () => null, restore: setup });
  // Сливаем с сохранённым: свёрнутое в других режимах, запросах и спринтах не теряется.
  const persist = () => {
    const set = load();
    for (const g of groups()) { if (g.classList.contains("collapsed")) set.add(id(g)); else set.delete(id(g)); }
    save(set);
  };

  document.addEventListener("click", (e) => {
    const all = e.target.closest("[data-group-all]");
    if (all) {
      for (const g of groups()) apply(g, all.dataset.groupAll === "collapse");
      persist();
      return;
    }
    const h = e.target.closest(".grp-h");
    if (!h || e.target.closest("a")) return;
    const g = h.closest("[data-group]");
    apply(g, !g.classList.contains("collapsed"));
    persist();
  });
})();
