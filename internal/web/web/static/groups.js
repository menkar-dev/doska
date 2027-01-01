// localStorage: tb.groups.<page> holds groups folded by hand, .open the unfolded ones, the rest follow the board.
// The mode is part of the id, so "none" of epics does not fold "none" of assignees.
(() => {
  const page = document.querySelector("[data-groups]");
  if (!page) return;
  const screen = page.dataset.groups;
  // the server reads the choice on the next visit
  document.addEventListener("click", (e) => {
    const a = e.target.closest("a[data-group-mode]");
    if (a) document.cookie = "tb_" + (screen === "board" ? "lanes" : "group_" + screen) + "=" + a.dataset.groupMode + "; path=/; max-age=31536000; SameSite=Lax";
  });
  const store = "tb.groups." + screen;
  const storeOpen = store + ".open";
  const mode = (document.querySelector("[data-group-current]") || {}).dataset?.groupCurrent || "none";
  if (mode === "none") return;
  // a refresh replaces #main and detaches the old nodes
  const groups = () => [...document.querySelectorAll("[data-group]")];
  const id = (g) => mode + "/" + g.dataset.group;
  const defaultCollapsed = () => (document.querySelector("[data-group-current]") || {}).dataset?.groupDefault === "collapsed";
  const load = (key) => { try { return new Set(JSON.parse(localStorage.getItem(key) || "[]")); } catch (e) { return new Set(); } };
  const save = (key, set) => { try { localStorage.setItem(key, JSON.stringify([...set])); } catch (e) { /* storage unavailable */ } };

  const apply = (g, collapsed) => {
    g.classList.toggle("collapsed", collapsed);
    // or a bulk action would touch issues out of sight
    if (collapsed) for (const c of g.querySelectorAll("input.pick:checked")) { c.checked = false; c.dispatchEvent(new Event("change", { bubbles: true })); }
    const b = g.querySelector("[data-group-toggle]");
    if (b) b.setAttribute("aria-expanded", String(!collapsed));
  };

  const fold = () => document.querySelector("[data-group-fold]");
  // the label names the next action
  const paint = () => {
    document.dispatchEvent(new CustomEvent("tb:groups"));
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
      st.textContent = n > 0 && n < all.length ? t("js.groups.partial", n, all.length) : "";
    }
  };

  if (screen === "board") try {
    const old = JSON.parse(localStorage.getItem("tb.board.lanes-off") || "null");
    if (Array.isArray(old)) save(store, new Set([...load(store), ...old.map((x) => String(x).replace(":", "/"))]));
    localStorage.removeItem("tb.board.lanes-off");
  } catch (e) { /* storage unavailable */ }

  let n = 0;
  // was: what was folded before a live refresh; nothing folds or unfolds by itself before the reader's eyes
  const setup = (was) => {
    const off = load(store), on = load(storeOpen), dflt = defaultCollapsed();
    const busy = groups().some((g) => !g.hasAttribute("data-group-done"));
    for (const g of groups()) {
      const body = g.querySelector(".grp-body") || g;
      if (!body.id) body.id = "grp-body-" + ++n;
      const b = g.querySelector("[data-group-toggle]");
      if (b) b.setAttribute("aria-controls", body.id);
      const done = g.hasAttribute("data-group-done") && (was && was.has(id(g)) ? was.get(id(g)) : busy);
      apply(g, off.has(id(g)) || ((dflt || done) && !on.has(id(g))));
    }
    paint();
  };
  setup();
  // markup arrives unfolded after a refresh
  if (window.TB && window.TB.hooks) window.TB.hooks.push({ save: () => new Map(groups().map((g) => [id(g), g.classList.contains("collapsed")])), restore: setup });
  // only the touched ones are stored, the rest follow the board setting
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
    if (window.TBUsage) TBUsage.count("use.fold_all");
  };

  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-group-fold]")) { foldAll(); return; }
    const h = e.target.closest(".grp-h, .yt-lane");
    if (!h || e.target.closest("a") || (e.target.closest("button") && !e.target.closest("[data-group-toggle]"))) return;
    const g = h.closest("[data-group]");
    apply(g, !g.classList.contains("collapsed"));
    persist([g]);
  });

  // e.code: on a Russian layout the key gives another letter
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
