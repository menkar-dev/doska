// The server draws the choices (<template> in the field's row).
(() => {
  "use strict";
  const T = window.t;
  const TB = window.TB;
  const { yes, askText } = TB || {};
  const main = document.getElementById("main");
  if (!TB || !main) return;

  const issue = () => main.querySelector("article.yt-issue");
  const taskID = () => { const a = issue(); return a ? a.dataset.task : ""; };
  const updatedAt = () => { const a = issue(); return a ? a.dataset.updated : ""; };

  // values and updated_at of one snapshot
  async function freshPage() {
    const r = await fetch(location.href, { cache: "no-store" });
    const root = r.ok && new DOMParser().parseFromString(await r.text(), "text/html").getElementById("main");
    const a = root && root.querySelector("article.yt-issue");
    return a ? { root, updated: a.dataset.updated } : null;
  }

  // The one way to save an open edit: seen is updated_at and the value at opening. If that value did not change, retry
  // on the fresh version, else 409 with e.now. Our own save of the same key, landing after opening, is not a conflict.
  const sent = []; // done is when the answer came; the value of a failed save equals nothing
  async function guarded(key, seen, read, mine, body) {
    const own = { key, value: mine, done: Infinity };
    sent.push(own);
    if (sent.length > 20) sent.shift();
    try { return await send(); } catch (e) { own.value = NaN; throw e; } finally { own.done = Date.now(); }
    async function send() {
      for (let base = seen.base; ;) {
        try {
          const res = await TB.ack((x) => TB.api("PATCH", "/api/v1/issues/" + taskID(), { ...body, ...x, if_updated_at: base }));
          rebase(base, res.updated_at);
          return res;
        } catch (e) {
          if (e.status !== 409 || (e.data && e.data.warnings)) throw e;
          const now = await freshPage().catch(() => null);
          if (!now || now.updated === base) throw e;
          const value = read(now.root);
          const ours = sent.some((x) => x.key === key && x.value === value && x.done >= seen.at);
          if (value !== seen.value && !ours) { e.now = { base: now.updated, value, at: Date.now() }; throw e; }
          base = now.updated;
        }
      }
    }
  }

  function rowValue(root, field) {
    const row = fieldRow(field, root);
    if (!row) return null;
    if (row.dataset.current !== undefined) return row.dataset.current;
    const tpl = row.querySelector("template");
    const on = tpl ? [...tpl.content.querySelectorAll('.opt[aria-selected="true"]')].map((o) => o.dataset.value) : [];
    return on.join("\u0000");
  }
  const seenRow = (field) => ({ base: updatedAt(), value: rowValue(main, field), at: Date.now() });

  // the page is re-read on 409: a picker has nothing to lose
  function patch(body, ok, field, seen = seenRow(field)) {
    const row = fieldRow(field);
    if (row) row.classList.add("saving");
    const sent = custom(field) ? body.fields[field] : body[field];
    const p = guarded(field, seen, (root) => rowValue(root, field), [].concat(sent).join("\u0000"), body).catch((e) => {
      // the DoR/DoD dialog has already shown the 409 with warnings
      if (row) row.classList.remove("saving");
      if (e.status === 409 && !(e.data && e.data.warnings)) {
        e.message = T("js.issue.not_saved", e.message);
        TB.refresh();
      }
      throw e;
    });
    return TB.run(p, ok).then((res) => {
      const again = field && fieldRow(field); // the row is new now, #main was re-read
      // a field cleared while the empty ones are folded has folded away: the focus goes to what brings it back
      if (again && wantFocus && !pop) (again.offsetParent ? again : main.querySelector("[data-more-fields]") || again).focus({ preventScroll: true });
      wantFocus = false;
      return res;
    });
  }
  let wantFocus = false;

  const custom = (field) => !!field && field.startsWith("cf_");
  // a custom field travels in "fields", where an empty value is null
  const bodyOf = (field, value) => custom(field) ? { fields: { [field]: value === "" ? null : value } } : { [field]: value };

  const fieldRow = (name, root) => (root || main).querySelector('.yt-fields .fr[data-field="' + name + '"]');

  // the server moves an issue entering a sprint from the backlog to To Do
  const sprintControl = {
    move(value, label, seen) {
      const was = { ...fieldRow("sprint").dataset };
      return patch({ sprint: value }, value ? T("js.issue.moved_to", label) : T("js.issue.removed_sprint"), "sprint", seen)
        .then((t) => { if (t) TB.sprintMoved(was, value, t); });
    },
  };

  let pop = null; // { row, el, kind, field, start, seen }

  function closePop(focusRow) {
    if (!pop) return;
    const { row, el } = pop;
    pop = null;
    el.remove();
    row.classList.remove("open");
    row.setAttribute("aria-expanded", "false");
    if (focusRow && row.isConnected) row.focus({ preventScroll: true });
  }

  function hint(parts) {
    const pf = document.createElement("div");
    pf.className = "pf";
    for (const t of parts) {
      const s = document.createElement("span");
      s.textContent = t;
      pf.append(s);
    }
    return pf;
  }

  function openPop(row) {
    if (pop && pop.row === row) { closePop(true); return; }
    closePop(false);
    const kind = row.dataset.kind;
    const tpl = row.querySelector("template");
    const el = document.createElement("div");
    el.className = "yt-pop";
    const label = row.querySelector(".k").textContent;
    el.setAttribute("aria-label", label);
    const state = { row, el, kind, field: row.dataset.field, seen: seenRow(row.dataset.field) };
    if (kind === "list" || kind === "multi") {
      const list = document.createElement("div");
      list.className = "opts";
      list.setAttribute("role", "listbox");
      list.setAttribute("aria-label", label);
      if (kind === "multi") list.setAttribute("aria-multiselectable", "true");
      if (tpl) list.append(tpl.content.cloneNode(true));
      list.querySelectorAll(".ot").forEach((o) => { o.title = o.textContent; });
      list.querySelectorAll(".opt").forEach((o, i) => { o.id = "yt-opt-" + i; o.tabIndex = -1; });
      if (row.hasAttribute("data-search")) {
        const q = document.createElement("input");
        q.className = "q";
        q.type = "text";
        q.autocomplete = "off";
        q.placeholder = row.dataset.free ? T("js.issue.filter_new") : T("js.issue.filter");
        q.setAttribute("role", "combobox");
        q.setAttribute("aria-expanded", "true");
        q.setAttribute("aria-label", T("js.issue.filter_aria", label));
        q.addEventListener("input", () => filter(state));
        el.append(q);
        state.q = q;
      }
      el.append(list);
      state.list = list;
      if (state.q) {
        state.none = document.createElement("div");
        state.none.className = "note";
        state.none.setAttribute("role", "status");
        el.append(state.none);
      }
      state.start = selected(state).join("\u0000");
      el.append(hint(kind === "multi" ? [T("js.issue.h_choose"), T("js.issue.h_toggle"), T("js.issue.h_outside"), T("js.issue.h_cancel")] : [T("js.issue.h_choose"), T("js.issue.h_apply"), T("js.issue.h_close")]));
    } else if (kind === "input") {
      el.setAttribute("role", "dialog");
      const box = document.createElement("div");
      box.className = "yt-in";
      const inp = document.createElement(row.dataset.input === "textarea" ? "textarea" : "input");
      if (inp.tagName === "INPUT") inp.type = row.dataset.input === "date" ? "date" : "text";
      else inp.rows = 5;
      if (row.dataset.input === "number") inp.inputMode = "decimal";
      if (row.dataset.input === "url") inp.inputMode = "url";
      if (row.dataset.input === "hours") { inp.inputMode = "decimal"; inp.placeholder = row.dataset.placeholder || T("js.issue.hours_ph"); }
      inp.value = row.dataset.current || "";
      inp.setAttribute("aria-label", label);
      inp.autocomplete = "off";
      const acts = document.createElement("div");
      acts.className = "acts";
      const save = document.createElement("button");
      save.type = "button";
      save.className = "primary";
      save.textContent = T("js.issue.save");
      save.addEventListener("click", () => applyInput(state));
      const clear = document.createElement("button");
      clear.type = "button";
      clear.textContent = T("js.issue.clear");
      clear.addEventListener("click", () => { inp.value = ""; applyInput(state); });
      acts.append(save, clear);
      box.append(inp, acts);
      el.append(box, hint([T(inp.tagName === "TEXTAREA" ? "js.issue.h_save_long" : "js.issue.h_save"), T("js.issue.h_cancel")]));
      state.input = inp;
    } else if (kind === "worklog") {
      el.setAttribute("role", "dialog");
      if (tpl) el.append(tpl.content.cloneNode(true));
    } else {
      return;
    }
    row.append(el);
    row.classList.add("open");
    row.setAttribute("aria-expanded", "true");
    pop = state;
    if (state.list) {
      filter(state);
      const sel = state.list.querySelector('.opt[aria-selected="true"]:not([hidden])');
      setCur(state, sel || visibleOpts(state)[0]);
    }
    const first = state.q || state.input || el.querySelector("input, button") || (state.cur || null);
    if (first) first.focus({ preventScroll: true });
    place(row, el);
    el.scrollIntoView({ block: "nearest" });
  }

  // The panel is sticky: a popup below the window cannot be scrolled to. It opens where there is more room and fits it.
  function place(row, el) {
    const r = row.getBoundingClientRect();
    const below = innerHeight - r.bottom - 8;
    const above = r.top - parseFloat(getComputedStyle(document.documentElement).scrollPaddingTop);
    if (el.offsetHeight <= below || getComputedStyle(row.parentElement).position !== "sticky") return;
    const up = above > below;
    el.classList.toggle("up", up);
    el.style.maxHeight = "min(420px, 70vh, " + Math.max(120, Math.floor(up ? above : below)) + "px)";
  }

  const visibleOpts = (st) => [...st.list.querySelectorAll(".opt")].filter((o) => !o.hidden && o.getAttribute("aria-disabled") !== "true");

  function setCur(st, opt, still) {
    st.list.querySelectorAll(".opt.cur").forEach((o) => o.classList.remove("cur"));
    st.cur = opt || null;
    if (!opt) { if (st.q) st.q.removeAttribute("aria-activedescendant"); return; }
    opt.classList.add("cur");
    if (st.q) st.q.setAttribute("aria-activedescendant", opt.id);
    if (!still) opt.scrollIntoView({ block: "nearest" });
  }

  // offers the typed text as a new value
  function filter(st) {
    const q = st.q ? st.q.value.trim() : "";
    const ql = q.toLowerCase();
    let exact = false;
    for (const o of st.list.querySelectorAll(".opt:not(.free):not(.new)")) {
      const text = ((o.dataset.label || "") + " " + (o.dataset.also || "") + " " + o.textContent).toLowerCase();
      o.hidden = ql !== "" && !text.includes(ql);
      if ((o.dataset.value || "").toLowerCase() === ql || (o.dataset.label || "").toLowerCase() === ql) exact = true;
    }
    for (const g of st.list.querySelectorAll(".grp")) {
      let n = g.nextElementSibling, any = false;
      while (n && !n.classList.contains("grp")) { if (n.classList.contains("opt") && !n.hidden) any = true; n = n.nextElementSibling; }
      g.hidden = !any;
    }
    let free = st.list.querySelector(".opt.free");
    const tpl = st.row.dataset.free;
    if (tpl && q && !exact) {
      if (!free) {
        free = document.createElement("div");
        free.className = "opt free";
        free.setAttribute("role", "option");
        free.id = "yt-opt-free";
        free.tabIndex = -1;
        st.list.prepend(free);
      }
      free.dataset.value = q;
      free.dataset.label = q;
      free.textContent = tpl.replace("%s", q);
    } else if (free) {
      free.remove();
    }
    if (st.none) {
      const empty = !st.list.querySelector(".opt:not([hidden])");
      st.none.textContent = !empty ? "" : T("js.issue.no_match");
    }
    if (!st.cur || st.cur.hidden || !st.cur.isConnected) setCur(st, (ql && free) || visibleOpts(st)[0]);
  }

  // labels list all values, a list field one
  const selected = (st) => [...st.list.querySelectorAll('.opt[aria-selected="true"]')].map((o) => o.dataset.value);

  async function createIn(st, what) {
    const field = st.field;
    closePop(false);
    const back = () => { const r = fieldRow(field); if (r) r.focus({ preventScroll: true }); };
    if (what === "project") {
      const p = await TB.newProject();
      if (!p) { back(); return; }
      TB.say(T("js.app.project_created"));
      if (!await yes(T("js.issue.why_move", p.name))) { back(); return; }
      wantFocus = true;
      patch({ project: p.key }, T("js.issue.moved_to", p.name), field, st.seen);
      return;
    }
    if (what === "sprint") {
      const sp = await TB.newSprint();
      if (!sp) { back(); return; }
      wantFocus = true;
      sprintControl.move(String(sp.id), sp.name, st.seen);
      return;
    }
    const v = await TB.newRelease(issue().dataset.project);
    if (!v) { back(); return; }
    wantFocus = true;
    patch({ fix_version: String(v.id) }, T("js.app.release_created") + ": " + v.name, field, st.seen);
  }

  async function choose(st, opt) {
    if (!opt || opt.getAttribute("aria-disabled") === "true") return;
    if (opt.dataset.create) { createIn(st, opt.dataset.create); return; }
    if (st.kind === "multi") {
      const on = opt.getAttribute("aria-selected") === "true";
      if (opt.classList.contains("free")) {
        const made = document.createElement("div");
        made.className = "opt";
        made.setAttribute("role", "option");
        made.dataset.value = opt.dataset.value;
        made.dataset.label = opt.dataset.value;
        made.dataset.created = "1";
        made.id = "yt-opt-new-" + st.list.children.length;
        made.tabIndex = -1;
        made.setAttribute("aria-selected", "true");
        const tag = document.createElement("span");
        tag.className = "tag";
        tag.textContent = "#" + opt.dataset.value;
        made.append(tag);
        opt.replaceWith(made);
        if (st.q) { st.q.value = ""; filter(st); }
        setCur(st, made);
        return;
      }
      opt.setAttribute("aria-selected", on ? "false" : "true");
      return;
    }
    if (opt.getAttribute("aria-selected") === "true") { closePop(true); return; }
    const value = opt.dataset.value;
    const name = (opt.dataset.label || opt.textContent).trim();
    const label = st.row.querySelector(".k").textContent;
    const body = {};
    let ok = label + ": " + name;
    switch (st.field) {
      case "status": {
        const cat = opt.dataset.category;
        if (cat === "waiting" || cat === "cancelled") {
          const why = await askText(cat === "waiting" ? T("js.app.why_waiting", name) : T("js.app.why_cancelled"));
          if (why === null) return;
          if (why.trim()) body.comment = why.trim();
        }
        break;
      }
      case "project":
        if (!await yes(T("js.issue.why_move", name))) return;
        break;
      case "sprint":
        wantFocus = true;
        closePop(false);
        sprintControl.move(value, name, st.seen);
        return;
      case "assignee":
        if (!value) ok = T("js.issue.unassigned");
        else if (!await againAfterLost(value)) return;
        break;
    }
    Object.assign(body, bodyOf(st.field, value));
    wantFocus = true;
    closePop(false);
    patch(body, ok, st.field, st.seen);
  }

  async function againAfterLost(value) {
    const lost = main.querySelector("[data-runs][data-lost]"), who = document.querySelector("#dlg-launch select[name=who]");
    if (!lost || !who || ![...who.options].some((o) => o.value === "agent:" + value)) return true;
    return yes(T("js.app.launch_lost", lost.dataset.lost), { danger: true });
  }

  // labels are sent as one edit when the picker closes
  function applyMulti(st) {
    const now = selected(st);
    if (now.join("\u0000") === st.start) { closePop(true); return; }
    if (custom(st.field)) {
      const names = [...st.list.querySelectorAll('.opt[aria-selected="true"]')].map((o) => o.dataset.label);
      const label = st.row.querySelector(".k").textContent;
      wantFocus = true;
      closePop(false);
      patch(bodyOf(st.field, now), now.length ? label + ": " + names.join(", ") : T("js.issue.cleared", label), st.field, st.seen);
      return;
    }
    const created = st.list.querySelector('.opt[data-created="1"][aria-selected="true"]') !== null;
    const body = { tags: now };
    if (created) body.create_labels = true;
    wantFocus = true;
    closePop(false);
    patch(body, now.length ? T("js.issue.labels", now.join(", ")) : T("js.issue.labels_cleared"), st.field, st.seen);
  }

  function applyInput(st) {
    const v = st.input.value.trim();
    if (v === (st.row.dataset.current || "")) { closePop(true); return; }
    const label = st.row.querySelector(".k").textContent;
    const body = bodyOf(st.field, v);
    wantFocus = true;
    closePop(false);
    patch(body, v ? label + ": " + v : T("js.issue.cleared", label), st.field, st.seen);
  }

  main.addEventListener("click", (e) => {
    const b = e.target.closest("[data-copy-branch]");
    if (b) navigator.clipboard.writeText(b.dataset.copyBranch).then(() => TB.say(T("js.issue.branch_copied")), () => TB.say(T("js.issue.copy_failed"), true));
  });

  main.addEventListener("click", (e) => {
    if (pop && e.target.closest(".yt-pop")) {
      const opt = e.target.closest(".yt-pop .opt");
      if (opt && pop.list) { e.preventDefault(); choose(pop, opt); }
      return;
    }
    const row = e.target.closest(".yt-fields .fr[tabindex]");
    if (!row || e.target.closest("a, button, input")) return;
    openPop(row);
  });

  // labels and input fields are applied then
  // one highlight for the mouse and the keys; the list does not scroll under the mouse
  main.addEventListener("mousemove", (e) => {
    const opt = pop && pop.list && e.target.closest(".yt-pop .opt");
    if (opt && opt !== pop.cur && opt.getAttribute("aria-disabled") !== "true") setCur(pop, opt, true);
  });

  document.addEventListener("mousedown", (e) => {
    if (!pop || pop.el.contains(e.target) || pop.row.contains(e.target)) return;
    if (pop.kind === "multi") applyMulti(pop);
    else if (pop.kind === "input") applyInput(pop);
    else closePop(false);
  }, true);

  main.addEventListener("keydown", (e) => {
    const row = e.target.closest && e.target.closest(".yt-fields .fr[tabindex]");
    if (!row) return;
    if (!pop || pop.row !== row) {
      if (e.target === row && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); openPop(row); }
      return;
    }
    const st = pop;
    // single keys go to the picker, not the page
    e.stopPropagation();
    if (e.key === "Escape") {
      e.preventDefault();
      closePop(true);
      return;
    }
    if (st.kind === "input") {
      // a new line in a long text, Ctrl+Enter saves it
      if (e.key === "Enter" && (st.input.tagName !== "TEXTAREA" || e.ctrlKey || e.metaKey)) { e.preventDefault(); applyInput(st); }
      return;
    }
    if (!st.list) return; // the worklog form: Enter submits it itself
    const opts = visibleOpts(st);
    const i = opts.indexOf(st.cur);
    switch (e.key) {
      case "ArrowDown": e.preventDefault(); setCur(st, opts[Math.min(opts.length - 1, i + 1)] || opts[0]); return;
      case "ArrowUp": e.preventDefault(); setCur(st, opts[Math.max(0, i - 1)] || opts[0]); return;
      case "Home": if (e.target !== st.q) { e.preventDefault(); setCur(st, opts[0]); } return;
      case "End": if (e.target !== st.q) { e.preventDefault(); setCur(st, opts[opts.length - 1]); } return;
      case "Enter": e.preventDefault(); choose(st, st.cur); return;
      case "Tab": if (st.kind === "multi") applyMulti(st); else closePop(false); return;
      case " ": if (e.target !== st.q && st.cur) { e.preventDefault(); choose(st, st.cur); } return;
    }
  });

  // X-Filename: another site cannot send such a header
  async function upload(file, name) {
    const res = await TBErr.fetch("/api/v1/issues/" + taskID() + "/attachments", {
      method: "POST", body: file, credentials: "same-origin",
      headers: { "X-Filename": encodeURIComponent(name), "Content-Type": file.type || "application/octet-stream" },
    });
    let data = {};
    try { data = await res.json(); } catch (_) { /* a body without JSON */ }
    if (res.status === 401) throw TBErr.signedOut();
    if (!res.ok) throw new Error("\"" + name + "\": " + TBErr.text(res, data));
    return data;
  }

  // a pasted image is named "image.png", so add the time
  function pastedName(file) {
    const ext = (file.type.split("/")[1] || "png").replace("jpeg", "jpg");
    const d = new Date(), p = (n) => String(n).padStart(2, "0");
    return "pasted-" + d.getFullYear() + p(d.getMonth() + 1) + p(d.getDate()) + "-" + p(d.getHours()) + p(d.getMinutes()) + p(d.getSeconds()) + "." + ext;
  }

  const imagesOf = (e) => [...(e.clipboardData ? e.clipboardData.files : [])].filter((f) => /^image\//.test(f.type));

  // a paste outside an input is a new attachment
  document.addEventListener("paste", (e) => {
    const a = issue();
    if (!a || a.hasAttribute("data-readonly")) return;
    const t = e.target;
    if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
    const files = imagesOf(e);
    if (!files.length) return;
    e.preventDefault();
    (async () => {
      let n = 0;
      try {
        for (const f of files) { await upload(f, pastedName(f)); n++; }
        TB.say(T("js.issue.attached", n));
      } catch (err) {
        TB.say((n ? T("js.issue.attached_then", n) : "") + err.message, true);
      }
      TB.refresh();
    })();
  });

  // If the field was changed elsewhere: 409, the text stays and Save again overwrites. No auto-refresh while open
  // (typing()).

  const editors = new Map(); // field -> { field, value, base, start, conflict, sel }
  const NAMES = { title: T("js.issue.n_summary"), description: T("js.issue.n_description"), refs: T("js.issue.n_refs") };

  const rawOf = (field, root) => {
    const t = (root || main).querySelector('template[data-raw="' + field + '"]');
    return t ? t.content.textContent : "";
  };
  const inlineEl = (field) => main.querySelector('[data-inline="' + field + '"]');

  function startEdit(field, state) {
    const el = inlineEl(field);
    if (!el || el.hasAttribute("data-editing")) return;
    const ed = state || { field, value: rawOf(field), base: updatedAt(), at: Date.now(), start: rawOf(field), conflict: false };
    editors.set(field, ed);
    const wrap = el.closest("[data-refs-empty]");
    if (wrap) wrap.hidden = false;
    const add = main.querySelector("[data-add-refs]");
    if (add && field === "refs") add.hidden = true;
    el.setAttribute("data-editing", "");
    el.removeAttribute("tabindex");
    el.replaceChildren(field === "title" ? titleEditor(ed) : textEditor(ed));
    const box = el.querySelector("input, textarea");
    if (ed.conflict) showConflict(ed);
    box.focus({ preventScroll: field !== "title" });
    if (ed.sel) box.setSelectionRange(ed.sel[0], ed.sel[1]);
    else if (field === "title") box.select();
    if (box.tagName === "TEXTAREA") grow(box);
  }

  function actsRow(ed) {
    const acts = document.createElement("div");
    acts.className = "acts";
    const save = document.createElement("button");
    save.type = "button";
    save.className = "primary";
    save.textContent = T("js.issue.save");
    save.dataset.inlineSave = ed.field;
    save.disabled = !!ed.saving;
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.textContent = T("js.issue.cancel");
    cancel.dataset.inlineCancel = ed.field;
    const help = document.createElement("span");
    help.className = "muted";
    for (const [k, t] of [["Ctrl Enter", T("js.issue.k_save")], ["Esc", T("js.issue.k_cancel")]]) {
      const kbd = document.createElement("span");
      kbd.className = "yt-kbd";
      kbd.textContent = k;
      help.append(kbd, t);
    }
    acts.append(save, cancel, help);
    return acts;
  }

  function titleEditor(ed) {
    const box = document.createElement("div");
    box.className = "yt-editing yt-title-edit";
    const inp = document.createElement("input");
    inp.className = "area";
    inp.maxLength = 200;
    inp.value = ed.value;
    inp.setAttribute("aria-label", T("js.issue.summary"));
    inp.dataset.inlineInput = ed.field;
    box.append(inp, actsRow(ed));
    return box;
  }

  // the board's renderer knows **bold**, `code`, [links](https://…), lists and quotes
  const MARKS = [
    ["B", T("js.issue.mk_bold"), "**", "**"], ["`code`", T("js.issue.mk_code"), "`", "`"], [T("js.issue.mk_link_label"), T("js.issue.mk_link"), "[", "](https://)"],
    [T("js.issue.mk_list_label"), T("js.issue.mk_list"), "- ", ""], [T("js.issue.mk_quote_label"), T("js.issue.mk_quote"), "> ", ""],
  ];

  function textEditor(ed) {
    const box = document.createElement("div");
    box.className = "yt-editing";
    box.setAttribute("aria-label", T("js.issue.editing", NAMES[ed.field]));
    const bar = document.createElement("div");
    bar.className = "bar";
    bar.append("Markdown ·");
    for (const [label, title, pre, post] of MARKS) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "mk";
      b.textContent = label;
      b.title = title;
      b.dataset.mark = pre + "\u0000" + post;
      bar.append(b);
    }
    const tip = document.createElement("span");
    tip.className = "tip";
    tip.textContent = ed.field === "description" ? T("js.issue.tip_paste") : T("js.issue.tip_refs");
    bar.append(tip);
    const ta = document.createElement("textarea");
    ta.className = "area";
    ta.value = ed.value;
    ta.rows = ed.field === "refs" ? 3 : 8;
    ta.setAttribute("aria-label", T("js.issue.md_aria", NAMES[ed.field]));
    ta.dataset.inlineInput = ed.field;
    box.append(bar, ta, actsRow(ed));
    return box;
  }

  function grow(ta) {
    ta.style.height = "auto";
    ta.style.height = Math.min(Math.max(ta.scrollHeight + 2, 120), window.innerHeight * 0.7) + "px";
  }

  function mark(ta, spec) {
    const [pre, post] = spec.split("\u0000");
    const a = ta.selectionStart, b = ta.selectionEnd, v = ta.value;
    let mid = v.slice(a, b);
    if (post === "" && mid.includes("\n")) mid = mid.split("\n").map((l) => pre + l).join("\n");
    else mid = pre + mid + post;
    ta.setRangeText(mid, a, b, "end");
    if (a === b && post) ta.setSelectionRange(a + pre.length, a + pre.length);
    ta.focus();
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function stopEdit(field) {
    editors.delete(field);
    // the drawn text is gone from the node
    TB.refresh();
  }

  function showConflict(ed) {
    const el = inlineEl(ed.field);
    const box = el && el.querySelector(".yt-editing");
    if (!box || box.querySelector(".conflict")) return;
    const p = document.createElement("p");
    p.className = "conflict";
    p.setAttribute("role", "alert");
    p.textContent = T("js.issue.conflict");
    box.insertBefore(p, box.querySelector(".acts"));
  }

  function saveEdit(field) {
    const ed = editors.get(field);
    const el = inlineEl(field);
    const box = el && el.querySelector("[data-inline-input]");
    if (!ed || !box || ed.saving) return;
    const v = field === "title" ? box.value.trim() : box.value;
    if (field === "title" && !v) { TB.say(T("js.issue.empty_summary"), true); box.focus(); return; }
    if (v === ed.start && !ed.conflict) { editors.delete(field); TB.refresh(); return; }
    ed.value = box.value;
    const btn = el.querySelector("[data-inline-save]");
    if (btn) { btn.disabled = true; btn.setAttribute("aria-busy", "true"); }
    ed.saving = true;
    const ready = () => {
      ed.saving = false;
      const now = inlineEl(field) && inlineEl(field).querySelector("[data-inline-save]"); // the page may have been redrawn
      if (now) { now.disabled = false; now.removeAttribute("aria-busy"); }
    };
    const p = guarded(field, { base: ed.base, value: ed.start, at: ed.at }, (root) => rawOf(field, root), v, { [field]: v }).then((res) => {
      editors.delete(field); // a re-read after success does not bring the editor back
      return res;
    }).catch((e) => {
      if (e.status === 409) {
        e.message = T("js.issue.conflict_short");
        ed.conflict = true;
        // the next Save starts from the fresh version and overwrites knowingly
        TB.refresh().then(() => { ed.base = updatedAt(); ed.at = Date.now(); ed.start = rawOf(field); showConflict(ed); }).finally(ready);
      } else ready();
      throw e;
    });
    TB.run(p, T("js.issue.field_saved", NAMES[field]));
  }

  // or the next edit of open fields would hit 409
  function rebase(from, to) {
    if (!to) return;
    for (const ed of editors.values()) if (ed.base === from) ed.base = to;
    // before the re-read, or a false 409
    const a = issue();
    if (a && a.dataset.updated === from) a.dataset.updated = to;
  }

  TB.hooks.push({
    save() {
      const out = [];
      for (const ed of editors.values()) {
        const box = inlineEl(ed.field) && inlineEl(ed.field).querySelector("[data-inline-input]");
        if (box) { ed.value = box.value; ed.sel = [box.selectionStart, box.selectionEnd]; }
        out.push(ed);
      }
      return { list: out, focus: document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.inlineInput : "" };
    },
    restore(st) {
      if (pop && !pop.el.isConnected) pop = null; // the field is gone: a click outside must not save it
      editors.clear();
      for (const ed of st.list) startEdit(ed.field, ed);
      const f = st.focus && inlineEl(st.focus);
      const box = f && f.querySelector("[data-inline-input]");
      if (box) box.focus({ preventScroll: true });
    },
  });

  main.addEventListener("click", (e) => {
    const save = e.target.closest("[data-inline-save]");
    if (save) { e.preventDefault(); saveEdit(save.dataset.inlineSave); return; }
    const cancel = e.target.closest("[data-inline-cancel]");
    if (cancel) { e.preventDefault(); stopEdit(cancel.dataset.inlineCancel); return; }
    const mk = e.target.closest("button[data-mark]");
    if (mk) { e.preventDefault(); const ta = mk.closest(".yt-editing").querySelector("textarea"); if (ta) mark(ta, mk.dataset.mark); return; }
    if (e.target.closest("[data-add-refs]")) { e.preventDefault(); startEdit("refs"); return; }
    const el = e.target.closest("[data-inline]:not([data-editing])");
    if (!el || e.target.closest("a, button, input, textarea")) return;
    // selecting text to copy is not an edit
    const sel = window.getSelection && String(window.getSelection());
    if (sel && el.contains(window.getSelection().anchorNode)) return;
    startEdit(el.dataset.inline);
  });

  main.addEventListener("keydown", (e) => {
    const inp = e.target.closest && e.target.closest("[data-inline-input]");
    if (inp) {
      const field = inp.dataset.inlineInput;
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); stopEdit(field); return; }
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey || field === "title")) { e.preventDefault(); saveEdit(field); return; }
      if (e.key === "Tab" && !e.shiftKey && field === "title" && inlineEl("description")) {
        e.preventDefault();
        if (!editors.has("description")) startEdit("description");
        else inlineEl("description").querySelector("textarea").focus();
      }
      return;
    }
    const el = e.target.matches && e.target.matches("[data-inline]:not([data-editing])") ? e.target : null;
    if (el && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); startEdit(el.dataset.inline); }
  });
  main.addEventListener("input", (e) => { if (e.target.matches("textarea[data-inline-input]")) grow(e.target); });

  main.addEventListener("paste", (e) => {
    const ta = e.target.closest && e.target.closest("textarea[data-inline-input]");
    if (!ta) return;
    const files = imagesOf(e);
    if (!files.length) return;
    e.preventDefault();
    e.stopPropagation();
    (async () => {
      for (const f of files) {
        const name = pastedName(f);
        const marker = T("js.issue.uploading", name);
        ta.setRangeText(marker + "\n", ta.selectionStart, ta.selectionEnd, "end");
        try {
          const at = await upload(f, name);
          ta.value = ta.value.replace(marker, "![" + name + "](/api/v1/attachments/" + at.id + "/raw)");
          TB.say(T("js.issue.attached_one", name));
        } catch (err) {
          ta.value = ta.value.replace(marker + "\n", "");
          TB.say(err.message, true);
        }
        grow(ta);
      }
    })();
  }, true);

  // The choice is per browser; a re-read resets the section's attributes, so a hook sets them again.
  const ACT_TAB = "tb.activity.tab", ACT_ORDER = "tb.activity.order";
  const TABS = ["all", "comments", "history", "time"];
  const stored = (k, ok, def) => { try { const v = localStorage.getItem(k); return ok.includes(v) ? v : def; } catch (_) { return def; } };
  const store = (k, v) => { try { localStorage.setItem(k, v); } catch (_) { /* private mode, lasts until reload */ } };
  function applyActivity() {
    const sec = main.querySelector("[data-activity]");
    if (!sec) return;
    const tab = stored(ACT_TAB, TABS, "all"), order = stored(ACT_ORDER, ["oldest", "newest"], "oldest");
    sec.dataset.show = tab;
    sec.dataset.order = order;
    for (const b of sec.querySelectorAll("[data-act-tab]")) {
      const on = b.dataset.actTab === tab;
      b.setAttribute("aria-selected", on ? "true" : "false");
      b.tabIndex = on ? 0 : -1;
    }
    const o = sec.querySelector("[data-act-order]");
    if (o) o.textContent = order === "newest" ? T("js.issue.newest") : T("js.issue.oldest");
  }
  applyActivity();
  TB.hooks.push({ save() { return null; }, restore() { applyActivity(); } });

  main.addEventListener("click", (e) => {
    const tab = e.target.closest("[data-act-tab]");
    if (tab) { store(ACT_TAB, tab.dataset.actTab); applyActivity(); return; }
    if (e.target.closest("[data-act-order]")) {
      store(ACT_ORDER, stored(ACT_ORDER, ["oldest", "newest"], "oldest") === "newest" ? "oldest" : "newest");
      applyActivity();
      return;
    }
    const rep = e.target.closest("button[data-reply]");
    if (rep) {
      const li = rep.closest("li.entry");
      const raw = li.querySelector("template[data-reply-text]");
      const text = raw ? raw.content.textContent.trim() : "";
      const ta = main.querySelector("form[data-form=comment] textarea");
      if (!ta) return;
      const quote = text.split("\n").slice(0, 6).map((l) => "> " + l).join("\n");
      const who = rep.dataset.author === TB.me ? "" : "@" + rep.dataset.author + " ";
      ta.value = (ta.value ? ta.value.replace(/\s*$/, "\n\n") : "") + quote + "\n\n" + who;
      ta.focus();
      ta.setSelectionRange(ta.value.length, ta.value.length);
      ta.scrollIntoView({ block: "nearest" });
    }
  });
  main.addEventListener("keydown", (e) => {
    const tab = e.target.closest && e.target.closest("[data-act-tab]");
    if (tab && (e.key === "ArrowRight" || e.key === "ArrowLeft")) {
      e.preventDefault();
      const all = [...tab.parentElement.querySelectorAll("[data-act-tab]")];
      const next = all[(all.indexOf(tab) + (e.key === "ArrowRight" ? 1 : all.length - 1)) % all.length];
      store(ACT_TAB, next.dataset.actTab);
      applyActivity();
      main.querySelector('[data-act-tab="' + next.dataset.actTab + '"]').focus();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && e.target.matches && e.target.matches("form[data-form=comment] textarea")) {
      e.preventDefault();
      e.target.form.requestSubmit();
    }
  });

  // A list edit goes without if_updated_at, the server merges. Item text goes through guarded (clEdit).
  const clSend = (key, ops, refocus) => TB.run(TB.api("PATCH", "/api/v1/issues/" + taskID(), { fields: { [key]: ops } })).then(() => {
    if (!refocus) return;
    const f = main.querySelector('[data-checklist="' + key + '"] ' + refocus);
    if (f) f.focus();
  });
  main.addEventListener("change", (e) => {
    const box = e.target.closest("input[data-cl-item]");
    if (!box) return;
    const ops = { check: [], uncheck: [] };
    ops[box.checked ? "check" : "uncheck"].push(box.dataset.clItem);
    box.disabled = true;
    clSend(box.closest("[data-checklist]").dataset.checklist, ops);
  });
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-cl-add]");
    if (!f) return;
    e.preventDefault();
    const text = f.elements.text.value.trim();
    if (!text) return;
    unfolded.add("add:" + f.closest("[data-checklist]").dataset.checklist); // the form stays for the next item
    clSend(f.closest("[data-checklist]").dataset.checklist, { add: [{ text, required: f.elements.required.checked }] }, "[data-cl-add] input[name=text]");
  });
  const clText = (root, id) => {
    const el = root.querySelector('li[data-cl-id="' + CSS.escape(id) + '"] .cl-text');
    return el && el.textContent;
  };
  const clKept = new Map(); // unsaved edits that wait for the person
  function clEdit(li, key, kept) {
    const was = li.querySelector(".cl-edit-in"), id = li.dataset.clId;
    if (was) { was.focus(); return; }
    const ed = kept || {
      key, text: clText(main, id), required: !!li.querySelector('[data-cl-act="req"][aria-pressed="true"]'), conflict: "", busy: false,
      aria: li.querySelector('[data-cl-act="edit"]').getAttribute("aria-label"),
      seen: { base: updatedAt(), value: clText(main, id), at: Date.now() },
    };
    const inp = document.createElement("input");
    Object.assign(inp, { value: ed.text, maxLength: 200, className: "cl-edit-in" });
    inp.setAttribute("aria-label", ed.aria);
    const label = li.querySelector("label");
    if (label) label.replaceWith(inp); else li.prepend(inp);
    const keep = () => {
      const k = clKept.get(id);
      if (k && k.inp.isConnected) { k.note.textContent = ed.conflict; return; }
      const note = document.createElement("p");
      note.className = "conflict";
      note.setAttribute("role", "alert");
      note.textContent = ed.conflict;
      li.append(note);
      inp.dataset.conflict = "";
      clKept.set(id, { ed, inp, note });
    };
    if (kept) keep();
    if (!kept || ed.focus) inp.focus();
    if (!kept) inp.select();
    const finish = (save) => {
      if (ed.busy) return;
      ed.busy = true;
      const text = inp.value.trim(), focused = document.activeElement === inp, gone = ed.seen.value === null;
      inp.blur(); // or the re-read would keep it as open
      if (!save || !text || (text === ed.seen.value && !ed.conflict)) { clKept.delete(id); TB.refresh(); return; }
      const ops = gone ? { add: [{ text, required: ed.required }] } : { edit: [{ id, text }] };
      TB.run(guarded("cl:" + id, ed.seen, (root) => clText(root, id), text, { fields: { [key]: ops } }).then((res) => {
        clKept.delete(id);
        return res;
      }).catch((e) => {
        if (e.status === 409) e.message = T("js.issue.conflict_short");
        if (e.now) ed.seen = e.now;
        ed.conflict = !e.now ? e.message : e.now.value === null ? T("js.issue.cl_gone") : T("js.issue.cl_conflict", e.now.value);
        ed.busy = false;
        if (!clKept.has(id)) ed.text = inp.value;
        keep();
        if (focused && document.activeElement === document.body) inp.focus();
        if (!inp.isConnected) TB.refresh(); // the page was re-read during the request: bring the field back with a warning
        throw e;
      }));
    };
    inp.addEventListener("keydown", (e) => {
      if (e.key === "Enter") { e.preventDefault(); finish(true); }
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); finish(false); }
    });
    inp.addEventListener("blur", () => { if (!ed.conflict) finish(true); }); // overwriting someone else's text takes an explicit Enter
  }
  // a deleted item is a temporary row at the end of the same list
  function clPlace(id, key) {
    const li = main.querySelector('li[data-cl-id="' + CSS.escape(id) + '"]');
    const box = li ? null : main.querySelector('[data-checklist="' + key + '"]');
    if (!box) return li;
    let ul = box.querySelector("ul.cl-items");
    if (!ul) {
      ul = document.createElement("ul");
      ul.className = "cl-items";
      box.querySelector("summary").after(ul);
    }
    const made = document.createElement("li");
    made.className = "cl-item";
    made.dataset.clId = id;
    ul.append(made);
    return made;
  }
  TB.hooks.push({
    save() {
      for (const k of clKept.values()) if (k.inp.isConnected) { k.ed.text = k.inp.value; k.ed.focus = document.activeElement === k.inp; }
    },
    restore() {
      for (const [id, k] of [...clKept]) {
        if (k.inp.isConnected) continue;
        clKept.delete(id);
        const li = clPlace(id, k.ed.key);
        if (li) clEdit(li, k.ed.key, k.ed);
      }
    },
  });
  main.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-cl-act]");
    if (!b) return;
    const li = b.closest("li[data-cl-id]");
    const key = b.closest("[data-checklist]").dataset.checklist;
    const id = li.dataset.clId, pos = Number(li.dataset.clPos);
    switch (b.dataset.clAct) {
      case "edit": return clEdit(li, key);
      case "del": return clSend(key, { remove: [id] });
      case "req": return clSend(key, { edit: [{ id, required: b.getAttribute("aria-pressed") !== "true" }] });
      case "up": return clSend(key, { move: [{ id, to: pos - 1 }] }, '[data-cl-id="' + id + '"] [data-cl-act="up"]');
      case "down": return clSend(key, { move: [{ id, to: pos + 1 }] }, '[data-cl-id="' + id + '"] [data-cl-act="down"]');
    }
  });
  TB.hooks.push({
    save() { return [...main.querySelectorAll("details[data-checklist]")].map((d) => [d.dataset.checklist, d.open]); },
    restore(st) {
      for (const [k, open] of st) {
        const d = main.querySelector('details[data-checklist="' + k + '"]');
        if (d) d.open = open;
      }
    },
  });

  // Empty sections are folded, on a phone all fields but four too; what was unfolded stays so across refreshes of the page.
  const unfolded = new Set();
  const PRIMARY = ["status", "priority", "assignee", "sprint"]; // the four in sight on a phone
  function applyFold() {
    for (const el of main.querySelectorAll("[data-fold]")) el.classList.toggle("shown", unfolded.has(el.dataset.fold));
    for (const b of main.querySelectorAll("[data-unfold]")) b.setAttribute("aria-expanded", unfolded.has(b.dataset.unfold) ? "true" : "false");
    const aside = main.querySelector(".yt-issue > .yt-fields");
    if (!aside) return;
    let extra = 0;
    const rows = [...aside.querySelectorAll(".fr")];
    // four in sight: those of PRIMARY the screen has, the next ones in place of the hidden
    const inSight = new Set(rows.filter((r) => PRIMARY.includes(r.dataset.field)));
    for (const r of rows) if (inSight.size < PRIMARY.length && !["watchers", "sprints"].includes(r.dataset.field)) inSight.add(r);
    for (const row of rows) {
      const f = row.dataset.field, isExtra = !inSight.has(row);
      row.classList.toggle("f-extra", isExtra);
      if (f !== "watchers" && isExtra) extra++;
    }
    const all = unfolded.has("fields");
    aside.classList.toggle("all", all);
    let b = aside.querySelector("[data-more-fields]");
    if (!b) {
      b = document.createElement("button");
      b.type = "button";
      b.className = "yt-more";
      b.dataset.moreFields = "";
      b.append(document.createElement("span"));
      aside.append(b);
    }
    b.setAttribute("aria-expanded", all ? "true" : "false");
    b.firstChild.textContent = all ? T("js.issue.fields_less") : window.tn("js.issue.fields_more", extra);
  }
  function unfold(what) {
    unfolded.add(what);
    applyFold();
  }
  applyFold();
  TB.hooks.unshift({ save() { return null; }, restore() { applyFold(); } });

  // a section somebody worked in stays open, or a refresh could hide what they are typing
  main.addEventListener("focusin", (e) => {
    const list = e.target.closest("[data-checklist]");
    if (list) unfolded.add(list.dataset.checklist);
    if (list && e.target.closest("[data-cl-add]")) unfolded.add("add:" + list.dataset.checklist);
    if (e.target.closest(".yt-add-link")) unfolded.add("link");
  });

  main.addEventListener("click", (e) => {
    if (e.target.closest("[data-more-fields]")) {
      if (!unfolded.delete("fields")) unfolded.add("fields");
      closePop(false);
      applyFold();
      return;
    }
    const b = e.target.closest("[data-unfold]");
    if (!b) return;
    const what = b.dataset.unfold;
    const link = what === "link" && main.querySelector(".yt-add-link");
    if (link && link.open) { // the form has no summary of its own to close it
      link.open = false;
      unfolded.delete(what);
      applyFold();
      return;
    }
    unfold(what);
    if (link) link.open = true;
    const box = link || main.querySelector('[data-fold="' + what + '"]');
    if (!box) return;
    const first = box.querySelector("input[name=text], select, a, button:not([data-cl-more])");
    if (first) first.focus({ preventScroll: true });
    box.scrollIntoView({ block: "nearest" });
  });

  main.addEventListener("click", (e) => {
    const b = e.target.closest("[data-cl-more]");
    if (!b) return;
    const li = b.closest("li");
    const on = !li.classList.contains("acts-open");
    li.classList.toggle("acts-open", on);
    b.setAttribute("aria-expanded", on ? "true" : "false");
  });
  TB.hooks.push({
    save() { return [...main.querySelectorAll(".cl-item.acts-open")].map((li) => li.dataset.clId); },
    restore(ids) {
      for (const id of ids) {
        const b = main.querySelector('li[data-cl-id="' + CSS.escape(id) + '"] [data-cl-more]');
        if (b) b.click();
      }
    },
  });

  // S and Shift+S on the issue: the sprint field is unfolded for them. False when there is nothing to do.
  function sprintKey(choose) {
    const row = fieldRow("sprint");
    if (!row || !row.hasAttribute("tabindex")) return false;
    if (!choose && !row.dataset.quick) return false;
    unfold("fields");
    if (choose) openPop(row);
    else TB.moveSprint(row, row.dataset.quick);
    return true;
  }

  window.TBIssue = { closePop, patch, upload, sprintKey };
})();
