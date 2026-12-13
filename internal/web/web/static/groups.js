// Группы списков: сворачивание заголовком, кнопка и клавиша Z «свернуть/развернуть все».
// В localStorage под страницей лежат два списка: tb.groups.<стр> — свёрнутые вручную (прежний формат),
// tb.groups.<стр>.open — развёрнутые вручную; у остальных групп состояние берётся из настройки доски.
// Режим входит в id, чтобы «none» эпиков не гасил «none» исполнителей.
(() => {
  const page = document.querySelector("[data-groups]");
  if (!page) return;
  const store = "tb.groups." + page.dataset.groups;
  const storeOpen = store + ".open";
  const mode = (document.querySelector("[data-group-current]") || {}).dataset?.groupCurrent || "none";
  if (mode === "none") return;
  // Каждый раз заново: refresh подменяет #main, прежние узлы отцеплены.
  const groups = () => [...document.querySelectorAll("[data-group]")];
  const id = (g) => mode + "/" + g.dataset.group;
  const defaultCollapsed = () => (document.querySelector("[data-group-current]") || {}).dataset?.groupDefault === "collapsed";
  const load = (key) => { try { return new Set(JSON.parse(localStorage.getItem(key) || "[]")); } catch (e) { return new Set(); } };
  const save = (key, set) => { try { localStorage.setItem(key, JSON.stringify([...set])); } catch (e) { /* хранилище недоступно */ } };

  const apply = (g, collapsed) => {
    g.classList.toggle("collapsed", collapsed);
    // Свёрнутое не должно оставаться выбранным: массовое действие задело бы невидимые задачи.
    if (collapsed) for (const c of g.querySelectorAll("input.pick:checked")) { c.checked = false; c.dispatchEvent(new Event("change", { bubbles: true })); }
    const b = g.querySelector("[data-group-toggle]");
    if (b) b.setAttribute("aria-expanded", String(!collapsed));
  };

  const fold = () => document.querySelector("[data-group-fold]");
  // Подпись — следующее действие; «свёрнуто N из M» только в смешанном состоянии.
  const paint = () => {
    const b = fold();
    if (!b) return;
    const all = groups(), n = all.filter((g) => g.classList.contains("collapsed")).length;
    const act = n < all.length ? "collapse" : "expand";
    b.dataset.foldAction = act;
    b.title = t("js.groups." + act + "_title");
    const lbl = b.querySelector("[data-fold-label]");
    if (lbl) lbl.textContent = t("js.groups." + act + "_all");
    b.setAttribute("aria-controls", all.map((g) => (g.querySelector(".grp-body") || g).id).join(" "));
    b.toggleAttribute("aria-disabled", !all.length);
    const st = document.querySelector("[data-fold-state]");
    if (st) {
      st.hidden = !(n > 0 && n < all.length);
      st.textContent = st.hidden ? "" : t("js.groups.partial", n, all.length);
    }
  };

  let n = 0;
  const setup = () => {
    const off = load(store), on = load(storeOpen), dflt = defaultCollapsed();
    for (const g of groups()) {
      const body = g.querySelector(".grp-body") || g;
      if (!body.id) body.id = "grp-body-" + ++n;
      const b = g.querySelector("[data-group-toggle]");
      if (b) b.setAttribute("aria-controls", body.id);
      apply(g, off.has(id(g)) || (dflt && !on.has(id(g))));
    }
    paint();
  };
  setup();
  // Серверная разметка после refresh приходит развёрнутой — состояние возвращаем из хранилища.
  if (window.TB && window.TB.hooks) window.TB.hooks.push({ save: () => null, restore: setup });
  // Пишем только тронутые группы: остальные следуют настройке доски. Состояния других режимов и спринтов не теряются.
  const persist = (list) => {
    const off = load(store), on = load(storeOpen);
    for (const g of list) {
      const [add, del] = g.classList.contains("collapsed") ? [off, on] : [on, off];
      add.add(id(g));
      del.delete(id(g));
    }
    save(store, off);
    save(storeOpen, on);
    paint();
  };
  const foldAll = () => {
    const b = fold();
    if (!b || !groups().length) return;
    const collapse = b.dataset.foldAction !== "expand";
    for (const g of groups()) apply(g, collapse);
    persist(groups());
  };

  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-group-fold]")) { foldAll(); return; }
    const h = e.target.closest(".grp-h");
    if (!h || e.target.closest("a")) return;
    const g = h.closest("[data-group]");
    apply(g, !g.classList.contains("collapsed"));
    persist([g]);
  });

  // По e.code: на русской раскладке это «я». В полях ввода и с модификаторами не срабатывает.
  document.addEventListener("keydown", (e) => {
    if (e.code !== "KeyZ" || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || e.defaultPrevented) return;
    if (e.getModifierState && e.getModifierState("AltGraph")) return;
    const el = e.target;
    if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
    if (document.getElementById("keys-help") || document.querySelector("dialog[open]")) return;
    e.preventDefault();
    foldAll();
  });
})();
