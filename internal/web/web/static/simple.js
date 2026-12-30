// The board of a simple project. Names are data: nodes are built with textContent, never from markup.
(function () {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-simple]")) return;

  const board = () => main.querySelector("[data-simple]");
  const project = () => board().dataset.project;
  const sections = () => [...main.querySelectorAll(".sc")];
  const section = (key) => sections().find((s) => s.dataset.col === key);
  const cardsOf = (sec) => [...sec.querySelectorAll(".scard")];
  const card = (id) => main.querySelector('.scard[data-id="' + CSS.escape(String(id)) + '"]');
  const columnsURL = (key) => "/api/v1/projects/" + encodeURIComponent(project()) + "/columns" + (key ? "/" + encodeURIComponent(key) : "");
  // changes run one after another: each reads the board the previous one left
  let queue = Promise.resolve();
  const later = (fn) => { queue = queue.then(fn).catch(() => {}); return queue; };

  function el(tag, attrs, ...kids) {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) n.setAttribute(k, v);
    n.append(...kids);
    return n;
  }
  function crossButton() {
    const b = el("button", { type: "button", class: "icb", "data-cancel": "", "aria-label": T("js.simple.cancel") });
    b.innerHTML = '<svg class="ic" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8"/></svg>';
    return b;
  }

  // ---- new card and new column ----
  let comp = null; // {col, text} of the open new card field
  let adding = null; // text of the open new column field

  function drawCard(focus) {
    for (const x of main.querySelectorAll(".sc > .comp")) x.remove();
    for (const b of main.querySelectorAll(".addc")) b.hidden = false;
    const sec = comp && section(comp.col);
    if (!sec || !sec.querySelector(".addc")) return;
    const text = el("textarea", { rows: "2", maxlength: "200", placeholder: T("js.simple.card_ph"), "aria-label": T("js.simple.card_label") });
    text.value = comp.text;
    const box = el("div", { class: "comp", "data-comp": "" }, text,
      el("div", { class: "r" }, el("button", { type: "button", class: "primary", "data-save-card": "" }, T("js.simple.add")), crossButton()));
    sec.querySelector(".addc").hidden = true;
    sec.querySelector(".addc").before(box);
    if (focus) text.focus();
  }
  function openCard(col) {
    comp = { col, text: comp ? comp.text : "" };
    drawCard(true);
  }
  function closeCard() {
    const col = comp && comp.col;
    comp = null;
    drawCard(false);
    const b = col && section(col) && section(col).querySelector(".addc");
    if (b) b.focus();
  }
  let saving = false;
  function saveCard() {
    const title = comp ? comp.text.replace(/\s+/g, " ").trim() : "";
    if (!title || saving) return;
    saving = true;
    const col = comp.col, sent = comp.text;
    later(async () => {
      try {
        await TB.ack((x) => TB.api("POST", "/api/v1/issues", { title, project: project(), status: col, ...x }));
        // only what was sent is cleared: the person may be typing the next one already
        if (comp && comp.text === sent) comp.text = "";
        await TB.refresh();
        drawCard(true);
      } catch (e) {
        if (!e.cancelled) TB.say(e.message, true);
      } finally {
        saving = false;
      }
    });
  }

  function drawColumn(focus) {
    const holder = main.querySelector("[data-addcol]");
    if (!holder) return;
    holder.querySelector(".comp")?.remove();
    const button = holder.querySelector("[data-add-column]");
    button.hidden = adding !== null;
    if (adding === null) return;
    const name = el("input", { maxlength: "60", autocomplete: "off", "aria-label": T("js.simple.col_label"), placeholder: T("js.simple.col_label"), "data-col-new": "" });
    name.value = adding;
    holder.append(el("div", { class: "comp" }, name,
      el("div", { class: "r" }, el("button", { type: "button", class: "primary", "data-save-column": "" }, T("js.simple.add")), crossButton())));
    if (focus) {
      name.focus();
      name.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  }
  function saveColumn() {
    const label = (adding || "").trim();
    if (!label || saving) return;
    saving = true;
    later(async () => {
      try {
        await TB.api("POST", columnsURL(), { label });
        adding = null;
        await TB.refresh();
        drawColumn(false);
        main.querySelector("[data-add-column]")?.focus();
      } catch (e) {
        TB.say(e.message, true);
      } finally {
        saving = false;
      }
    });
  }

  // ---- order and column of a card ----
  const mayEnter = (c, sec) => c.closest(".sc") === sec ? c.hasAttribute("data-plan") : (c.dataset.allowed || "").split(" ").includes(sec.dataset.col);

  // index counts the cards of the column without the moved one
  async function place(id, col, index) {
    const c = card(id), sec = section(col);
    if (!c || !sec || !mayEnter(c, sec)) return;
    const from = c.closest(".sc");
    if (from === sec && cardsOf(sec).indexOf(c) === index) return;
    const others = cardsOf(sec).filter((x) => x !== c);
    const next = others[index], prev = others[index - 1];
    const rank = next ? { before: Number(next.dataset.id) } : prev ? { after: Number(prev.dataset.id) } : null;
    const send = async () => {
      if (from !== sec) await TB.ack((x) => TB.api("PATCH", "/api/v1/issues/" + id, { status: col, ...x }));
      if (rank && c.hasAttribute("data-plan")) await TB.api("POST", "/api/v1/issues/" + id + "/move", rank);
    };
    await TB.run(send(), T("js.simple.moved"));
  }

  function step(id, key) {
    later(async () => {
      const c = card(id);
      if (!c) return;
      const sec = c.closest(".sc"), at = cardsOf(sec).indexOf(c);
      if (key === "ArrowUp" && at > 0) await place(id, sec.dataset.col, at - 1);
      else if (key === "ArrowDown" && at < cardsOf(sec).length - 1) await place(id, sec.dataset.col, at + 1);
      else if (key === "ArrowLeft" || key === "ArrowRight") {
        const all = sections(), to = all[all.indexOf(sec) + (key === "ArrowLeft" ? -1 : 1)];
        if (to) await place(id, to.dataset.col, Math.min(at, cardsOf(to).length));
      }
      card(id)?.querySelector(".stitle").focus();
    });
  }

  let dragged = null; // {card} or {col}
  const clearMarks = () => main.querySelectorAll(".drop-before, .drop-after, .drop-col, .col-before, .col-after")
    .forEach((x) => x.classList.remove("drop-before", "drop-after", "drop-col", "col-before", "col-after"));
  main.addEventListener("dragstart", (e) => {
    const head = e.target.closest?.("[data-col-head]");
    const c = e.target.closest?.(".scard[draggable=true]");
    if (head) {
      const sec = head.closest(".sc");
      dragged = { col: sec.dataset.col };
      sec.classList.add("dragging");
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", sec.dataset.col);
    } else if (c) {
      dragged = { card: c.dataset.id };
    }
  });
  main.addEventListener("dragend", () => {
    dragged = null;
    clearMarks();
    main.querySelectorAll(".sc.dragging").forEach((x) => x.classList.remove("dragging"));
  });
  // where the dragged thing would land, or null when it may not
  function target(e) {
    const sec = e.target.closest(".sc");
    if (!sec || !dragged) return null;
    if (dragged.col) {
      const all = sections(), from = all.indexOf(section(dragged.col));
      const r = sec.getBoundingClientRect(), after = e.clientX > r.left + r.width / 2;
      let to = all.indexOf(sec) + (after ? 1 : 0);
      if (from < to) to--;
      return { sec, after, to, from };
    }
    const c = card(dragged.card);
    if (!c || !mayEnter(c, sec)) return null;
    const others = cardsOf(sec).filter((x) => x !== c);
    let index = others.findIndex((x) => {
      const r = x.getBoundingClientRect();
      return e.clientY < r.top + r.height / 2;
    });
    if (index < 0) index = others.length;
    return { sec, others, index };
  }
  main.addEventListener("dragover", (e) => {
    const t = target(e);
    if (!t) return;
    e.preventDefault();
    clearMarks();
    if (dragged.col) {
      if (t.sec.dataset.col !== dragged.col) t.sec.classList.add(t.after ? "col-after" : "col-before");
      return;
    }
    t.sec.classList.add("drop-col");
    if (t.others[t.index]) t.others[t.index].classList.add("drop-before");
    else if (t.others.length) t.others[t.others.length - 1].classList.add("drop-after");
  });
  main.addEventListener("drop", (e) => {
    const t = target(e);
    if (!t) return;
    e.preventDefault();
    clearMarks();
    const what = dragged;
    dragged = null;
    if (what.col) {
      if (t.to !== t.from) moveColumn(what.col, t.to);
    } else {
      later(() => place(what.card, t.sec.dataset.col, t.index));
    }
  });

  // ---- columns ----
  function moveColumn(key, position) {
    return later(() => TB.run(TB.api("PATCH", columnsURL(key), { position })));
  }

  let popFor = "";
  const pop = () => document.querySelector("[data-col-pop]");
  const popItems = () => [...pop().querySelectorAll(".o:not(:disabled):not([hidden])")];
  const menuButton = (key) => section(key)?.querySelector("[data-col-menu]");
  function placePop(key) {
    const btn = menuButton(key), p = pop();
    const all = sections(), i = all.indexOf(section(key));
    p.querySelector('[data-act="left"]').disabled = i === 0;
    p.querySelector('[data-act="right"]').disabled = i === all.length - 1;
    const finished = p.querySelector('[data-act="finished"]');
    finished.hidden = all[i].dataset.cat === "cancelled";
    finished.setAttribute("aria-checked", all[i].dataset.cat === "done" ? "true" : "false");
    p.hidden = false;
    const r = btn.getBoundingClientRect();
    p.style.top = Math.max(8, Math.min(r.bottom + 4, window.innerHeight - p.offsetHeight - 8)) + "px";
    p.style.left = Math.max(8, Math.min(r.right - p.offsetWidth, window.innerWidth - p.offsetWidth - 8)) + "px";
    btn.setAttribute("aria-expanded", "true");
  }
  function openPop(key) {
    if (!menuButton(key) || !pop()) return;
    closePop(false);
    popFor = key;
    placePop(key);
    popItems()[0]?.focus();
  }
  function closePop(focusBack) {
    const p = pop();
    if (!p || p.hidden) return;
    p.hidden = true;
    const btn = menuButton(popFor);
    btn?.setAttribute("aria-expanded", "false");
    if (focusBack) btn?.focus();
    popFor = "";
  }

  let renaming = null; // {col, text}
  function drawRename(focus) {
    const sec = renaming && section(renaming.col);
    if (!sec) return;
    const head = sec.querySelector("h2");
    const input = el("input", { maxlength: "60", autocomplete: "off", "aria-label": T("js.simple.col_label"), "data-col-rename": "" });
    input.value = renaming.text;
    head.draggable = false;
    head.querySelector(".t").hidden = true;
    head.querySelector(".t").before(input);
    if (focus) {
      input.focus();
      input.select();
    }
  }
  function endRename(save, focusBack) {
    if (!renaming) return;
    const { col, text } = renaming;
    renaming = null;
    const sec = section(col);
    sec?.querySelector("[data-col-rename]")?.remove();
    const head = sec?.querySelector("h2");
    if (head) {
      head.draggable = true;
      head.querySelector(".t").hidden = false;
    }
    if (focusBack) menuButton(col)?.focus();
    const label = text.trim();
    if (save && sec && label && label !== sec.dataset.label) later(() => TB.run(TB.api("PATCH", columnsURL(col), { label })));
  }

  function moveDialog(key, label) {
    const dlg = document.getElementById("dlg-column");
    return TB.formDialog(dlg, {
      focus: "select",
      prepare(f) {
        dlg.querySelector("[data-col-name]").textContent = label;
        f.elements.to.replaceChildren(...sections().filter((s) => s.dataset.col !== key).map((s) => new Option(s.dataset.label, s.dataset.col)));
      },
      submit: (f) => TB.api("DELETE", columnsURL(key) + "?to=" + encodeURIComponent(f.elements.to.value)),
    }).then((r) => { if (r) return TB.refresh(); });
  }
  async function removeColumn(key) {
    const sec = section(key), label = sec.dataset.label;
    if (cardsOf(sec).length) return moveDialog(key, label);
    if (!await TB.yes(T("js.simple.del_empty", label), { danger: true })) return;
    try {
      await TB.api("DELETE", columnsURL(key));
    } catch (e) {
      // cards the board does not show: old or filtered out
      if (e.status === 409) return moveDialog(key, label);
      TB.say(e.message, true);
    }
    await TB.refresh();
  }

  // marking or unmarking moves every closing date in the column, so a column with cards is asked about first
  async function markFinished(key) {
    const sec = section(key), done = sec.dataset.cat === "done", n = Number(sec.dataset.cards);
    const was = "doska.cat." + columnsURL(key);
    let category = "done";
    if (done) {
      category = localStorage.getItem(was);
      if (!["backlog", "active", "waiting"].includes(category)) category = "active";
    }
    if (n && !await TB.yes(T(done ? "js.simple.reopen_ask" : "js.simple.finish_ask", sec.dataset.label, n))) return;
    if (!done) localStorage.setItem(was, sec.dataset.cat);
    later(() => TB.run(TB.api("PATCH", columnsURL(key), { category })).then(() => menuButton(key)?.focus()));
  }

  function act(name) {
    const key = popFor, i = sections().indexOf(section(key));
    closePop(name === "delete");
    if (name === "rename") {
      renaming = { col: key, text: section(key).dataset.label };
      drawRename(true);
    } else if (name === "left" || name === "right") {
      moveColumn(key, i + (name === "left" ? -1 : 1)).then(() => menuButton(key)?.focus());
    } else if (name === "finished") {
      markFinished(key);
    } else if (name === "delete") {
      removeColumn(key);
    }
  }

  // ---- project menu, find, project picker: they sit in the header too ----
  const menu = () => main.querySelector("#smenu");
  const menuItems = () => [...menu().querySelectorAll("a, button")];
  function setMenu(open) {
    const m = menu();
    if (!m) return;
    m.hidden = !open;
    document.querySelector("[data-menu-open]")?.setAttribute("aria-expanded", open ? "true" : "false");
  }
  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-menu-open]")) {
      const open = menu().hidden;
      setMenu(open);
      if (open) menu().querySelector("[data-menu-close]").focus();
      return;
    }
    if (e.target.closest("[data-menu-close]")) {
      setMenu(false);
      document.querySelector("[data-menu-open]").focus();
      return;
    }
    if (menu() && !menu().hidden && !menu().contains(e.target)) setMenu(false);
    if (e.target.closest("[data-find-toggle]")) {
      const head = document.querySelector("header.top");
      head.classList.add("finding");
      head.querySelector(".sb-find input[type=search]").focus();
      return;
    }
    const menuBtn = e.target.closest("[data-col-menu]");
    if (menuBtn) {
      const key = menuBtn.closest(".sc").dataset.col;
      if (popFor === key) closePop(true);
      else openPop(key);
      return;
    }
    const item = e.target.closest("[data-col-pop] [data-act]");
    if (item) { act(item.dataset.act); return; }
    closePop(false);
  });
  document.addEventListener("change", (e) => {
    if (e.target.matches("[data-pick-project]")) e.target.form.submit();
  });
  // the form sits in nav, which a refresh replaces
  document.querySelector("header.top")?.addEventListener("focusout", (e) => {
    const find = e.target.closest(".sb-find");
    if (find && !find.querySelector("input[type=search]").value) find.closest("header").classList.remove("finding");
  });

  main.addEventListener("click", (e) => {
    const add = e.target.closest("[data-add-here]");
    if (add) { openCard(add.closest(".sc").dataset.col); return; }
    if (e.target.closest("[data-save-card]")) { saveCard(); return; }
    if (e.target.closest("[data-add-column]")) { adding = ""; drawColumn(true); return; }
    if (e.target.closest("[data-save-column]")) { saveColumn(); return; }
    const cancel = e.target.closest("[data-cancel]");
    if (cancel) {
      if (cancel.closest("[data-addcol]")) { adding = null; drawColumn(false); main.querySelector("[data-add-column]").focus(); }
      else closeCard();
    }
  });
  main.addEventListener("input", (e) => {
    if (e.target.closest("[data-comp]")) comp.text = e.target.value;
    else if (e.target.matches("[data-col-new]")) adding = e.target.value;
    else if (e.target.matches("[data-col-rename]")) renaming.text = e.target.value;
  });
  main.addEventListener("focusout", (e) => {
    // a refresh takes the field away too; only leaving it by hand saves
    if (e.target.matches("[data-col-rename]")) setTimeout(() => { if (e.target.isConnected && document.activeElement !== e.target) endRename(true, false); }, 0);
  });

  document.addEventListener("keydown", (e) => {
    const t = e.target;
    if (t.matches("[data-comp] textarea")) {
      if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); saveCard(); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeCard(); }
      return;
    }
    if (t.matches("[data-col-new]")) {
      if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); saveColumn(); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); adding = null; drawColumn(false); main.querySelector("[data-add-column]").focus(); }
      return;
    }
    if (t.matches("[data-col-rename]")) {
      if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); endRename(true, true); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); endRename(false, true); }
      return;
    }
    if (pop() && !pop().hidden) {
      const items = popItems(), i = items.indexOf(document.activeElement);
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closePop(true); }
      else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
      } else if (e.key === "Tab") closePop(false);
      return;
    }
    if (e.key === "Escape" && menu() && !menu().hidden) {
      setMenu(false);
      document.querySelector("[data-menu-open]").focus();
      return;
    }
    if (e.altKey && !e.ctrlKey && !e.metaKey && /^Arrow/.test(e.key)) {
      const c = t.closest?.(".scard") || main.querySelector(".scard.kb-cur");
      if (!c) return;
      e.preventDefault();
      step(c.dataset.id, e.key);
    }
  }, true);
  window.addEventListener("resize", () => closePop(false));

  // ---- what a refresh of the board would lose ----
  TB.hooks.push({
    save() {
      const a = document.activeElement;
      return {
        left: board()?.scrollLeft || 0,
        menu: menu() ? !menu().hidden : false,
        item: menu() && menu().contains(a) ? menuItems().indexOf(a) : -1,
        focus: a && a.matches("[data-comp] textarea") ? "card" : a && a.matches("[data-col-new]") ? "column" : a && a.matches("[data-col-rename]") ? "rename" : "",
      };
    },
    restore(k) {
      if (!board()) return;
      drawCard(k.focus === "card");
      drawColumn(k.focus === "column");
      drawRename(k.focus === "rename");
      setMenu(k.menu);
      if (k.item >= 0) menuItems()[k.item]?.focus();
      board().scrollLeft = k.left;
      // the column menu stays open over the new board
      if (popFor && menuButton(popFor)) placePop(popFor);
      else closePop(false);
    },
  });

  // an empty board asks for the first card at once
  if (board().hasAttribute("data-empty")) {
    const first = main.querySelector(".addc");
    if (first) openCard(first.closest(".sc").dataset.col);
  }
})();
