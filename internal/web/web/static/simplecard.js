// The card window of a simple project. Names are data: nodes are built with textContent, never from markup.
(function () {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  const main = document.getElementById("main");
  const win = () => main.querySelector("[data-cardwin]");
  if (!TB || !win()) return;

  const id = () => win().dataset.id;
  const url = () => "/api/v1/issues/" + id();
  const byKey = (key) => (key ? win()?.querySelector('[data-f="' + CSS.escape(key) + '"]') : null);
  // focus is never taken from someone who has gone on typing elsewhere
  const focus = (key) => {
    const a = document.activeElement, to = byKey(key);
    if (a !== to && win()?.contains(a) && a.matches("textarea, input:not([type=checkbox], [type=file])")) return;
    to?.focus({ preventScroll: true });
  };
  let queue = Promise.resolve();
  const later = (fn) => { queue = queue.then(fn).catch(() => {}); return queue; };
  const header = document.querySelector("header.top");
  if (header) header.inert = true;

  // every change goes through here: the board and the window are redrawn after it, and focus returns to back
  function patch(body, back) {
    return later(() => TB.run(TB.ack((x) => TB.api("PATCH", url(), { ...body, ...x }))).then(() => focus(back)));
  }

  // ---- popovers ----
  let open = ""; // name of the popover
  const pop = () => open && win().querySelector('[data-cpop="' + open + '"]');
  const trigger = (name) => win().querySelector('[data-pop="' + name + '"]');
  const items = () => [...pop().querySelectorAll(".o, input, button:not(.o)")];
  function show(name) {
    for (const p of win().querySelectorAll("[data-cpop]")) p.hidden = p.dataset.cpop !== name;
    for (const b of win().querySelectorAll("[data-pop]")) b.setAttribute("aria-expanded", b.dataset.pop === name ? "true" : "false");
    open = name;
  }
  function closePop(back) {
    const name = open;
    if (!name) return;
    show("");
    if (back) trigger(name)?.focus();
  }

  // ---- editing in place ----
  let edit = null; // {name, text, was, base}; name: title, description or item-<id>
  const holder = (name) => win().querySelector('[data-edit="' + name + '"]');
  const raw = (root, name) => root.querySelector('template[data-raw="' + name + '"]')?.content.textContent ?? null;
  const shown = (h) => h.querySelectorAll("h1, .md, button[data-open-edit]");

  function button(text, attr, cls) {
    const b = document.createElement("button");
    b.type = "button";
    b.textContent = text;
    b.setAttribute(attr, "");
    if (cls) b.className = cls;
    return b;
  }
  function drawEdit(focusIt) {
    const h = edit && holder(edit.name);
    if (!h) return;
    const item = edit.name.startsWith("item-");
    const field = document.createElement(item ? "input" : "textarea");
    field.value = edit.text;
    field.setAttribute("data-editor", "");
    field.setAttribute("data-f", "editor");
    field.maxLength = edit.name === "description" ? 100000 : 200;
    field.setAttribute("aria-label", T(item ? "js.simplecard.item_text" : edit.name === "title" ? "js.simplecard.card_title" : "js.simplecard.card_desc"));
    if (edit.name === "title") field.rows = 1;
    if (edit.name === "description") field.rows = 5;
    for (const x of shown(h)) x.hidden = true;
    h.append(field);
    if (edit.name === "description") {
      const row = document.createElement("div");
      row.className = "r";
      row.append(button(T("js.simplecard.save"), "data-edit-save", "primary"), button(T("js.simplecard.cancel"), "data-edit-cancel"));
      h.append(row);
    } else if (item) {
      const x = button("×", "data-item-remove", "x");
      x.setAttribute("aria-label", T("js.simplecard.item_remove"));
      h.append(x);
    }
    if (focusIt) {
      field.focus();
      field.setSelectionRange(field.value.length, field.value.length);
    }
  }
  function startEdit(name) {
    if (edit) endEdit(true, false);
    const text = raw(win(), name);
    if (text === null) return;
    edit = { name, text, was: text, base: win().dataset.updated };
    drawEdit(true);
  }
  function eraseEdit() {
    const h = holder(edit.name);
    if (!h) return;
    for (const x of h.querySelectorAll("[data-editor], .r, [data-item-remove]")) x.remove();
    for (const x of shown(h)) x.hidden = false;
  }
  const backOf = (name) => name.startsWith("item-") ? "it-" + name.slice(5) : name;

  // the card may have changed since the field was opened; only a change of this very text is a conflict
  const fresh = async () => {
    const r = await fetch(location.href, { cache: "no-store" });
    return new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-cardwin]");
  };
  async function saveText(e) {
    const body = { [e.name]: e.text };
    for (let base = e.base; ;) {
      try {
        return await TB.api("PATCH", url(), { ...body, if_updated_at: base });
      } catch (err) {
        if (err.status !== 409) throw err;
        const now = await fresh(), value = now && raw(now, e.name);
        if (!now || now.dataset.updated === base) throw err;
        base = now.dataset.updated;
        if (value !== e.was) {
          e.was = value;
          e.base = base;
          e.asked = true; // only Enter or Save replaces the other text now
          throw new Error(T("js.simplecard.conflict"));
        }
      }
    }
  }
  function endEdit(save, back) {
    if (!edit) return;
    const e = edit;
    eraseEdit();
    edit = null;
    const text = e.name === "description" ? e.text : e.text.replace(/\s+/g, " ").trim();
    if (save && text !== e.was) {
      let send = saveText;
      if (e.name.startsWith("item-")) {
        const item = e.name.slice(5), list = holder(e.name).closest("[data-list]").dataset.list;
        const fields = { [list]: text ? { edit: [{ id: item, text }] } : { remove: [item] } };
        send = () => TB.ack((x) => TB.api("PATCH", url(), { fields, ...x }));
      }
      if (e.name === "title" && !text) {
        TB.say(T("js.simplecard.title_empty"), true);
      } else {
        later(async () => {
          const sent = { ...e, text };
          try {
            await send(sent);
          } catch (err) {
            // the typed text stays in the field, with what the next save must be checked against
            if (edit) endEdit(true, false);
            edit = { ...sent, text: e.text };
            drawEdit(true);
            if (!err.cancelled) TB.say(err.message, true);
            return;
          }
          await TB.refresh();
          if (back) focus(backOf(e.name));
        });
        return;
      }
    }
    if (back) focus(backOf(e.name));
  }

  // ---- files ----
  async function upload(files) {
    try {
      for (const file of files) {
        const res = await TBErr.fetch(url() + "/attachments", {
          method: "POST", body: file, credentials: "same-origin",
          headers: { "X-Filename": encodeURIComponent(file.name), "Content-Type": file.type || "application/octet-stream" },
        });
        const data = await res.json().catch(() => ({}));
        if (res.status === 401) throw TBErr.signedOut();
        if (!res.ok) throw new Error("\"" + file.name + "\": " + TBErr.text(res, data));
      }
    } catch (e) {
      TB.say(e.message, true);
    }
    await TB.refresh();
    focus("attach");
  }

  // ---- events ----
  // the set is read when the request goes, and again after a conflict, so a label another person added stays
  async function sendLabel(key, on, extra) {
    for (let card = win(); ;) {
      const set = new Set([...card.querySelectorAll('[data-label-key][aria-checked="true"]')].map((b) => b.dataset.labelKey));
      if (on) set.add(key); else set.delete(key);
      try {
        return await TB.api("PATCH", url(), { tags: [...set], if_updated_at: card.dataset.updated, ...extra });
      } catch (err) {
        if (err.status !== 409) throw err;
        const now = await fresh();
        if (!now || now.dataset.updated === card.dataset.updated) throw err;
        card = now;
      }
    }
  }
  const typed = () => (edit && edit.text !== edit.was)
    || [...win().querySelectorAll('[data-form^="card-"] input, [data-form^="card-"] textarea')].some((x) => x.value.trim());
  let closing = false;
  async function close() {
    if (closing) return;
    closing = true;
    if (edit && edit.name !== "description" && !edit.asked) endEdit(true, false);
    // a request that hangs, or a long upload, must not hold the window
    const waiting = await Promise.race([queue.then(() => false), new Promise((ok) => setTimeout(ok, 2000, true))]);
    // replaced, so that Back does not open the card again
    if (!(waiting || typed()) || await TB.yes(T("js.simplecard.discard"), { danger: true })) location.replace(win().dataset.back);
    else closing = false;
  }

  main.addEventListener("click", (e) => {
    if (!win() || !e.target.closest(".cshade")) return;
    if (e.target.classList.contains("cshade")) {
      // a selection dragged out of the window ends on the shade too
      if (open) closePop(false);
      else if (pressed === e.target) close();
      return;
    }
    if (e.target.closest("[data-close]")) {
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      close();
      return;
    }
    const t = e.target.closest("button, [data-open-edit]");
    const inPop = e.target.closest("[data-cpop]");
    if (!t) { if (!inPop) closePop(false); return; }
    const d = t.dataset;
    if ("pop" in d) {
      if (open === d.pop) closePop(true);
      else { show(d.pop); items()[0]?.focus(); }
      return;
    }
    if ("setColumn" in d) { closePop(true); if (t.getAttribute("aria-checked") !== "true") patch({ status: d.setColumn }, "col"); }
    else if ("setWho" in d) { closePop(true); if (t.getAttribute("aria-checked") !== "true") patch({ assignee: d.setWho }, "who"); }
    else if ("labelKey" in d) {
      const on = t.getAttribute("aria-checked") !== "true";
      t.setAttribute("aria-checked", String(on));
      later(() => TB.run(sendLabel(d.labelKey, on)).then(() => focus("lb-" + d.labelKey)));
    } else if ("dueSave" in d || "dueClear" in d) {
      const due = "dueClear" in d ? "" : win().querySelector("[data-due-input]").value;
      closePop(true);
      patch({ due }, "due");
    } else if ("copyLink" in d) {
      closePop(true);
      const link = new URL(d.copyLink, location.href).href;
      (navigator.clipboard ? navigator.clipboard.writeText(link) : Promise.reject())
        .then(() => TB.say(T("js.simplecard.copied")), () => TB.say(T("js.simplecard.copy_failed"), true));
    } else if ("watch" in d) {
      closePop(true); // app.js sends it
    } else if ("openEdit" in d) {
      if (!e.target.closest("a")) startEdit(d.openEdit);
    } else if ("editSave" in d) endEdit(true, true);
    else if ("editCancel" in d) endEdit(false, true);
    else if ("itemRemove" in d) { edit.text = ""; endEdit(true, false); }
    else if ("attachOpen" in d) win().querySelector("[data-attach-input]").click();
    else if ("fileDelete" in d) {
      later(async () => {
        if (!await TB.yes(T("js.simplecard.file_delete", d.name), { danger: true })) return;
        await TB.run(TB.api("DELETE", "/api/v1/attachments/" + d.fileDelete));
        focus("attach");
      });
    }
    if (!inPop && !("pop" in d)) closePop(false);
  });
  let pressed = null;
  // neither the item's × nor a way to close may move the focus: leaving the field saves it
  main.addEventListener("mousedown", (e) => {
    pressed = e.target;
    if (e.target.closest("[data-item-remove], [data-close]") || e.target.classList.contains("cshade")) e.preventDefault();
  });
  main.addEventListener("change", (e) => {
    if (e.target.matches("[data-check]")) {
      const li = e.target.closest("[data-item]");
      patch({ fields: { [li.dataset.list]: { [e.target.checked ? "check" : "uncheck"]: [li.dataset.item] } } }, e.target.dataset.f);
    } else if (e.target.matches("[data-attach-input]")) {
      const files = [...e.target.files];
      later(() => upload(files));
    }
  });
  main.addEventListener("input", (e) => { if (edit && e.target.matches("[data-editor]")) edit.text = e.target.value; });
  main.addEventListener("focusout", (e) => {
    if (!e.target.matches("[data-editor]") || edit?.name === "description") return;
    // a refresh takes the field away too; only leaving it by hand saves
    setTimeout(() => {
      // a dialog takes the focus too, and its answer decides about the text
      if (edit?.asked || document.querySelector("dialog[open]")) return;
      if (e.target.isConnected && !holder(edit?.name)?.contains(document.activeElement)) endEdit(true, false);
    }, 0);
  });
  const sending = new Set();
  main.addEventListener("submit", (e) => {
    const f = e.target, kind = f.dataset.form || "";
    if (!kind.startsWith("card-")) return;
    e.preventDefault();
    const field = f.querySelector("input, textarea"), text = field.value.trim(), back = field.dataset.f;
    if (!text || sending.has(kind)) return;
    sending.add(kind);
    let send;
    if (kind === "card-comment") send = TB.api("POST", url() + "/comments", { text });
    else if (kind === "card-item") send = TB.api("PATCH", url(), { fields: { [f.dataset.list]: { add: [{ text }] } } });
    else send = sendLabel(text, true, { create_labels: true });
    // run() takes the form at once; the queue only lets close() wait for it
    const done = TB.run(send).then(() => focus(back)).finally(() => sending.delete(kind));
    later(() => done);
  });

  document.addEventListener("keydown", (e) => {
    if (!win() || document.querySelector("dialog[open]")) return;
    const t = e.target;
    if (t.matches("[data-editor]")) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); endEdit(false, true); }
      else if (e.key === "Enter" && !e.isComposing && (edit.name !== "description" || e.ctrlKey || e.metaKey)) { e.preventDefault(); endEdit(true, true); }
      return;
    }
    if (t.matches("[data-form=card-comment] textarea") && e.key === "Enter" && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      t.form.requestSubmit();
      return;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      if (open) closePop(true);
      else if (t.matches("textarea, input:not([type=checkbox])") && t.value) t.blur();
      else close();
      return;
    }
    if (e.key === "Tab" && !open) {
      // the window is modal: Tab goes round inside it
      const all = [...win().querySelectorAll("a[href], button, input, textarea, [tabindex='0']")].filter((x) => !x.disabled && x.offsetParent !== null);
      const first = all[0], last = all[all.length - 1];
      if (e.shiftKey && (t === first || !win().contains(t))) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && (t === last || !win().contains(t))) { e.preventDefault(); first.focus(); }
      return;
    }
    if (open && pop().contains(t)) {
      const all = items(), i = all.indexOf(t);
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && !t.matches("input[type=date]")) {
        e.preventDefault();
        all[(i + (e.key === "ArrowDown" ? 1 : all.length - 1)) % all.length].focus();
      } else if (e.key === "Tab") closePop(false);
    }
  }, true);

  // ---- what a refresh would lose ----
  TB.hooks.push({
    save() {
      const a = document.activeElement;
      const inside = win()?.contains(a);
      return {
        top: main.querySelector(".cshade")?.scrollTop || 0,
        f: inside ? a.dataset.f || "" : "",
        sel: inside && typeof a.selectionStart === "number" ? [a.selectionStart, a.selectionEnd] : null,
      };
    },
    restore(k) {
      if (!win()) return;
      show(open);
      drawEdit(false);
      main.querySelector(".cshade").scrollTop = k.top;
      focus(k.f);
      if (k.sel) byKey(k.f)?.setSelectionRange(...k.sel);
    },
  });

  win().focus({ preventScroll: true });
})();
