// The page keeps no state of its own: every change goes through REST /api, then #main is re-read from the server.
(function () {
  "use strict";
  const T = window.t, Tn = window.tn; // t is taken by the issue in closures
  const ME = document.body.dataset.me || "";
  const main = document.getElementById("main");
  const toast = document.getElementById("toast");
  let dragging = null;
  let group = [];

  function say(msg, bad) {
    toast.textContent = msg;
    toast.className = "show" + (bad ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, bad ? 6000 : 2500);
  }

  const askDlg = document.querySelector("[data-ask]");
  function openDialog(dlg, focusSel) {
    dlg.returnValue = "";
    if (!dlg.open) dlg.showModal();
    const f = dlg.querySelector(focusSel || "[autofocus], input:not([type=hidden]):not([disabled]), textarea, select");
    if (f) { f.focus(); if (f.select && f.tagName !== "SELECT") f.select(); }
  }
  // null on cancel, otherwise the string (o.field) or true
  function ask(text, o) {
    o = o || {};
    const d = askDlg, field = d.querySelector("[data-ask-field]"), inp = field.querySelector("input");
    d.querySelector("[data-ask-text]").textContent = text;
    field.hidden = !o.field;
    inp.value = o.value || "";
    inp.setAttribute("aria-label", text);
    d.querySelector("[data-ask-ok]").classList.toggle("danger", !!o.danger);
    d.querySelector("[data-dialog-close]").hidden = !!o.notice;
    d.dataset.askKind = o.field ? "prompt" : "confirm";
    return new Promise((resolve) => {
      d.addEventListener("close", () => resolve(d.returnValue === "ok" ? (o.field ? inp.value : true) : null), { once: true });
      openDialog(d, o.field ? "input" : "[data-ask-ok]");
    });
  }
  const yes = (text, o) => ask(text, o).then((v) => v !== null);
  const askText = (text, value, o) => ask(text, { ...o, field: true, value });
  document.addEventListener("click", (e) => {
    const c = e.target.closest("[data-dialog-close]");
    if (c) { e.preventDefault(); c.closest("dialog").close(); return; }
    const n = e.target.closest("[data-new]");
    if (n && creators[n.dataset.new]) { e.preventDefault(); creators[n.dataset.new](n); }
  });
  // data-new="kind" opens the dialog of that kind
  const creators = {};

  // The error stays inside: a toast would hide under the modal layer. null means closed.
  function formDialog(dlg, o) {
    return new Promise((resolve) => {
      const f = dlg.querySelector("form"), err = dlg.querySelector("[data-dialog-err]");
      let result = null;
      const onSubmit = async (e) => {
        e.preventDefault();
        const btn = f.querySelector("button.primary");
        err.hidden = true;
        for (const el of f.elements) { // the browser lets a value of spaces pass
          if (el.required && /^(text|search)$|^textarea$/.test(el.type) && !el.value.trim()) {
            err.textContent = T("js.app.required");
            err.hidden = false;
            el.focus();
            return;
          }
        }
        btn.disabled = true;
        try { result = await o.submit(f); dlg.close("ok"); } catch (x) { err.textContent = x.message; err.hidden = !x.message; }
        btn.disabled = false;
      };
      f.addEventListener("submit", onSubmit);
      const onCancel = (e) => { if (f.querySelector("button.primary").disabled) e.preventDefault(); }; // no Esc while the request is on its way
      dlg.addEventListener("cancel", onCancel);
      dlg.addEventListener("close", () => { f.removeEventListener("submit", onSubmit); dlg.removeEventListener("cancel", onCancel); resolve(result); }, { once: true });
      f.reset();
      err.hidden = true;
      if (o.prepare) o.prepare(f);
      openDialog(dlg, o.focus);
    });
  }

  async function nextSprintName() {
    const names = new Set(), all = await apiAll("/api/v1/sprints?closed=1");
    all.forEach((s) => names.add(s.name));
    let n = all.length + 1;
    while (names.has("Sprint " + n)) n++;
    return "Sprint " + n;
  }
  async function newSprint(o) {
    o = o || {};
    const d = document.getElementById("dlg-sprint");
    const next = o.name || await nextSprintName().catch(() => "");
    return formDialog(d, {
      focus: "input[name=name]",
      prepare(f) {
        f.elements.name.value = next;
        f.elements.goal.value = o.goal || "";
        f.elements.capacity.value = o.capacity || "";
        const t = d.querySelector("[data-dlg-title]"), ok = d.querySelector("[data-dlg-ok]");
        t.textContent = o.title || t.dataset.default;
        ok.textContent = o.ok || ok.dataset.default;
      },
      submit(f) {
        const b = {};
        new FormData(f).forEach((v, k) => { b[k] = String(v).trim(); });
        b.capacity = b.capacity === "" ? 0 : Number(b.capacity);
        return o.collect ? b : api("POST", "/api/v1/sprints", b);
      },
    }).then((r) => (r && !o.collect ? adoptedNote(r).then(() => r) : r));
  }
  // a window rather than a toast: the keys need time to be read
  async function adoptedNote(r) {
    const keys = (l) => l.map((x) => x.key || "#" + x.id).join(", ");
    const lines = [["adopted", "js.app.next_adopted"], ["adopted_skipped", "js.app.next_skipped"], ["archived_kept", "js.app.archived_kept"]]
      .filter(([k]) => r && r[k] && r[k].length).map(([k, m]) => Tn(m, r[k].length, keys(r[k]), r.adopted_into));
    for (const x of (r && r.adopted_skipped) || []) if (x.reason) lines.push(x.reason);
    if (lines.length) await ask(lines.join("\n\n"), { notice: true });
  }
  const issueDlg = document.getElementById("dlg-issue");
  const issueForm = () => issueDlg.querySelector("form");
  let wantState = "";
  // The statuses on offer differ between a sprint issue and a backlog one.
  function syncStates() {
    const f = issueForm(), sel = f.elements.status;
    const p = f.elements.project.selectedOptions[0], sp = f.elements.sprint.selectedOptions[0];
    const by = p && JSON.parse(f.dataset.states || "{}")[p.value];
    const list = by ? by[sp && sp.hasAttribute("data-enters") ? "sprint" : "backlog"] : [];
    sel.textContent = "";
    list.forEach((x, i) => {
      if (i && !x.initial && !p.hasAttribute("data-moves")) return;
      const o = new Option(x.label, x.key, i === 0, x.key === wantState || i === 0);
      o.dataset.how = i === 0 ? "own" : x.initial ? "initial" : "move";
      sel.add(o);
    });
    sel.closest("label").hidden = !sel.options.length;
  }
  const levelTypes = (name) => (document.body.dataset[name] || "").split(" ").filter(Boolean);
  const isTop = (t) => levelTypes("topTypes").includes(t), isSub = (t) => levelTypes("subTypes").includes(t);
  // only the projects that narrow the types are listed
  const typeSetOf = (f) => JSON.parse(f.elements.type.dataset.sets || "{}")[f.elements.project.value];
  function defaultType(f) {
    const set = typeSetOf(f), all = [...f.elements.type.options].filter((o) => !set || set.types.includes(o.value));
    return ((set && all.find((o) => o.value === set.default)) || all.find((o) => o.dataset.level === "1") || all[0] || {}).value;
  }
  const subType = (f) => [...f.elements.type.options].find((o) => o.dataset.level === "0" && (!typeSetOf(f) || typeSetOf(f).types.includes(o.value)))?.value;
  function syncParent() {
    const f = issueForm(), type = f.elements.type, set = typeSetOf(f), has = !!f.elements.parent.value, epic = has && isTop(f.dataset.parentType);
    for (const o of type.options) {
      o.hidden = !!set && !set.types.includes(o.value);
      o.disabled = o.hidden || (has && isTop(o.value)) || (epic && isSub(o.value));
    }
    if (!type.selectedOptions[0] || type.selectedOptions[0].disabled) {
      const open = [...type.options].filter((o) => !o.disabled), level = has && !epic ? "0" : "1";
      type.value = (open.find((o) => o.dataset.level === level) || open[0] || {}).value;
    }
    issueDlg.querySelector(".f-parent").hidden = isTop(type.value);
    issueDlg.querySelector("[data-create-parent-clear]").hidden = !has;
  }
  function setParent(id, label, type) {
    const f = issueForm(), b = issueDlg.querySelector("[data-create-parent]");
    f.elements.parent.value = id;
    f.dataset.parentType = type || "";
    b.textContent = id ? label || "#" + id : b.dataset.none;
    syncParent();
  }
  function pickParent(btn) {
    const f = issueForm(), found = new Map();
    openPicker(btn, {
      listLabel: T("js.app.link_issues"),
      placeholder: T("js.app.link_search"),
      inputLabel: T("js.app.parent_pick"),
      delay: 200,
      async load(q) {
        const p = new URLSearchParams({ limit: "20" }), q1 = q.replace(/^#/, "");
        if (q1) p.set("q", q1);
        else {
          p.set("type", levelTypes("topTypes").join(","));
          if (f.elements.project.value) p.set("project", f.elements.project.value);
        }
        try {
          const r = await api("GET", "/api/v1/issues?" + p);
          const items = (r.items || []).filter((t) => !isSub(t.type) && !(isTop(t.type) && isSub(f.elements.type.value))).slice(0, 8);
          items.forEach((t) => found.set(String(t.id), t));
          return { groups: [{ title: "", items: items.map((t) => ({ value: String(t.id), name: (t.key || "#" + t.id) + " " + t.title })) }], empty: T(q1 ? "js.app.link_none" : "js.app.link_type") };
        } catch (x) { return { groups: [], empty: x.message }; }
      },
      choose(o) {
        const t = found.get(o.dataset.value);
        const sub = subType(f);
        if (!isTop(t.type) && f.elements.type.value === defaultType(f) && sub) f.elements.type.value = sub;
        setParent(o.dataset.value, o.firstChild.textContent, t.type);
      },
    });
  }
  // What the chosen project and type show and ask for. The server checks it anyway.
  const SYSTEM_BOXES = ["description", "assignee", "reporter", "sprint", "parent", "priority", "estimate", "value", "due", "tags"];
  let screens = new Map(), asked = 0;
  const boxOf = (f, key) => key.startsWith("cf_") ? f.querySelector('[data-cf="' + key + '"]')
    : key === "reporter" ? f.querySelector(".f-reporter") : key === "parent" ? f.querySelector(".f-parent") : f.elements[key]?.closest("label, .f-ctl");
  async function applyScreen(f) {
    if (!f.hasAttribute("data-screens")) return;
    // a user field offers the people of the chosen project
    for (const i of f.querySelectorAll('[data-type="user"] input')) i.setAttribute("list", "cf-people-" + f.elements.project.value);
    const q = new URLSearchParams({ project: f.elements.project.value, type: f.elements.type.value }), mine = ++asked;
    let s = screens.get(String(q));
    if (!s) {
      try { s = await api("GET", "/api/v1/field-config?" + q); } catch (_) { return; }
      screens.set(String(q), s);
    }
    if (mine !== asked) return;
    const byKey = new Map(s.fields.map((x) => [x.key, x]));
    if (!f.defaultOrder) f.defaultOrder = [...f.children];
    for (const el of f.defaultOrder) f.append(el);
    for (const el of f.querySelectorAll(":scope > [data-create-more], :scope > [data-dialog-err], :scope > .modal-acts")) f.append(el);
    for (const key of [...SYSTEM_BOXES, ...[...f.querySelectorAll("[data-cf]")].map((el) => el.dataset.cf)]) {
      const el = boxOf(f, key), x = byKey.get(key);
      const on = !!x && x.on_create, req = on && x.required && !x.locked;
      el.classList.toggle("f-off", !on);
      el.classList.toggle("f-req", req);
      for (const c of el.querySelectorAll("input:not([type=hidden]):not([type=checkbox]), textarea, select")) c.required = req;
      if (el.dataset.cf) {
        el.hidden = !on;
        if (el.tagName === "FIELDSET") el.disabled = !on;
        else el.querySelector("input, textarea, select").disabled = !on;
      }
    }
    if (s.ordered) {
      const anchor = f.querySelector(":scope > .f-link");
      for (const x of s.fields) {
        const el = x.key !== "description" && boxOf(f, x.key);
        if (el && !["title", "project", "type", "status"].includes(x.key)) f.insertBefore(el, anchor);
      }
    }
    f.dataset.screen = String(q);
    if (f.querySelector("[data-create-more]")) foldIssue(f, f.classList.contains("all"));
  }
  // what the browser cannot check: a parent and a choice of several
  function missingRequired(f) {
    for (const el of f.querySelectorAll(".f-req")) {
      const empty = el.classList.contains("f-parent") ? !f.elements.parent.value && !isTop(f.elements.type.value)
        : el.tagName === "FIELDSET" && !el.querySelector("input:checked");
      if (empty) return (el.querySelector(".f-l") || el).textContent.trim();
    }
    return "";
  }
  // the values of the custom fields the form shows, a typed display name as its signature
  function customValues(f) {
    const out = {};
    for (const el of f.querySelectorAll("[data-cf]:not(.f-off)")) {
      const key = el.dataset.cf;
      if (el.dataset.type === "multiselect") {
        const on = [...el.querySelectorAll("input:checked")].map((i) => i.value);
        if (on.length) out[key] = on;
        continue;
      }
      let v = el.querySelector("input, textarea, select").value.trim();
      if (el.dataset.type === "user" && v) v = signatureOf(el.querySelector("input").list, v);
      if (v) out[key] = v;
    }
    return out;
  }
  function signatureOf(list, typed) {
    const people = [...(list?.options || [])];
    if (people.some((o) => o.value === typed)) return typed;
    const low = typed.toLowerCase(), same = people.find((o) => o.value.toLowerCase() === low);
    const hit = same ? [same] : people.filter((o) => (o.dataset.name || "").toLowerCase() === low);
    return hit.length === 1 ? hit[0].value : typed;
  }
  issueDlg.addEventListener("change", (e) => {
    if (e.target.name === "status") wantState = e.target.value;
    if (e.target.name === "project" || e.target.name === "sprint") syncStates();
    if (e.target.name === "type") issueForm().dataset.typePicked = "1";
    if (e.target.name === "project") {
      const f = issueForm(), type = f.elements.type, set = typeSetOf(f);
      // a type chosen by hand, or for a parent, stays while the project has it
      const kept = set && set.types.includes(type.value) && (f.dataset.typePicked || f.elements.parent.value);
      if (set && !kept) type.value = defaultType(f);
      syncParent();
    }
    if (e.target.name === "project" || e.target.name === "type") applyScreen(issueForm());
    if (e.target.name === "type") {
      if (isTop(e.target.value)) setParent("");
      else syncParent();
    }
  });
  issueDlg.addEventListener("click", (e) => {
    const pick = e.target.closest("[data-create-parent]");
    if (pick) {
      if (combo && combo.btn === pick) closeCombo(true);
      else pickParent(pick);
    } else if (e.target.closest("[data-create-parent-clear]")) {
      setParent("");
      issueDlg.querySelector("[data-create-parent]").focus();
    } else if (e.target.closest("[data-create-me]")) {
      const a = issueForm().elements.assignee;
      a.value = ME;
      a.focus();
    }
  });
  issueDlg.addEventListener("scroll", () => closeCombo(false), { passive: true });
  issueDlg.addEventListener("close", () => closeCombo(false));

  // A failed move or link goes to notes: keeping the form open would create a second issue on retry.
  async function createIssue(f, linkTo) {
    const data = formJSON(f), st = f.elements.status.selectedOptions[0], link = data.link_type;
    const sid = f.elements.sprint.selectedOptions[0]?.dataset.id;
    if (sid) data.sprint = sid; // "next"/"current" may mean another sprint by now
    delete data.link_type;
    // a typed display name goes to the API as its signature
    if (data.assignee) data.assignee = signatureOf(f.elements.assignee.list, data.assignee);
    const custom = customValues(f);
    for (const k of Object.keys(data)) if (k.startsWith("cf_")) delete data[k];
    if (Object.keys(custom).length) data.fields = custom;
    if (!st || st.dataset.how !== "initial") delete data.status;
    if (data.parent === "") delete data.parent; else data.parent = Number(data.parent);
    for (const k of ["estimate", "value", "assignee", "due", "description"]) if (!data[k]) delete data[k];
    const t = await withLabels((b) => ack((x) => api("POST", "/api/v1/issues", { ...b, ...x })), data);
    t.notes = [];
    if (st && st.dataset.how === "move" && st.value !== t.status) {
      try { Object.assign(t, await ack((x) => api("PATCH", "/api/v1/issues/" + t.id, { status: st.value, ...x }))); }
      catch (e) { t.notes.push(T("js.app.created_not_moved", st.label, e.message)); }
    }
    if (link && linkTo) {
      try { await api("POST", "/api/v1/issues/" + t.id + "/links", { type: link, to: linkTo }); }
      catch (e) { t.notes.push(T("js.app.created_not_linked", linkTo, e.message)); }
    }
    return t;
  }

  // Six fields show and one press shows the rest; filled ones always show. Whether the rest stays open is remembered.
  const MORE = "tb.create.more", LAST_PROJECT = "tb.create.project";
  const REST = ["sprint", "estimate", "tags", "status", "parent", "value", "due"];
  const storage = (key, value) => {
    try { if (value === undefined) return localStorage.getItem(key); localStorage.setItem(key, value); } catch (_) { /* private mode */ }
    return null;
  };
  function foldIssue(f, open) {
    const hidden = [];
    const boxes = REST.map((name) => [f.elements[name].closest("label, .f-ctl"), name === "status" ? wantState : f.elements[name].value]);
    for (const el of f.querySelectorAll("[data-cf]")) boxes.push([el, customValues(f)[el.dataset.cf]]);
    for (const [el, value] of boxes) {
      const rest = !value && !el.classList.contains("f-req");
      el.classList.toggle("f-more", rest);
      if (rest && !el.hidden && !el.classList.contains("f-off")) hidden.push(el.querySelector(".f-l").textContent.trim());
    }
    let b = f.querySelector("[data-create-more]");
    if (!b) {
      b = document.createElement("button");
      b.type = "button";
      b.className = "yt-more f-wide";
      b.dataset.createMore = "";
      f.querySelector("[data-dialog-err]").before(b);
    }
    f.classList.toggle("all", open);
    b.setAttribute("aria-expanded", open ? "true" : "false");
    b.hidden = !hidden.length;
    const names = hidden.slice(0, 3).map((n, i) => (i ? n.toLocaleLowerCase() : n)).join(", ");
    const closed = hidden.length > 3 ? T("js.app.more_fields", names, hidden.length - 3) : names;
    b.textContent = open ? T("js.app.fields_less") : closed;
  }
  issueDlg.addEventListener("click", (e) => {
    const b = e.target.closest("[data-create-more]");
    if (!b) return;
    const open = !issueForm().classList.contains("all");
    storage(MORE, open ? "1" : "0");
    foldIssue(issueForm(), open); // what is typed by now stays in sight
  });
  // the browser cannot point at a half-typed date in a folded field
  issueDlg.addEventListener("invalid", (e) => { if (e.target.closest(".f-more")) foldIssue(issueForm(), true); }, true);

  async function newIssue(btn, from) {
    const o = (btn && btn.dataset) || {}, d = issueDlg;
    if (d.open) return;
    const page = main.querySelector("article.yt-issue");
    from = from || (btn && btn.tagName ? btn : document.activeElement);
    const back = from && from !== document.body ? selectorsOf(from) : [];
    const choose = (sel, v) => { if (v !== undefined && [...sel.options].some((x) => x.value === v)) sel.value = v; };
    const t = await formDialog(d, {
      focus: "input[name=title]",
      prepare(f) {
        const here = o.project !== undefined ? o.project : page ? page.dataset.project : undefined;
        // nothing on the page names a project: the last one a card went to
        if (here !== undefined) choose(f.elements.project, here);
        else if (!new URLSearchParams(location.search).get("project")) choose(f.elements.project, storage(LAST_PROJECT) || undefined);
        f.elements.title.value = o.summary || "";
        // a child of an issue below the top level is a subtask when the project has a type for one
        f.elements.type.value = o.type || (o.parent && o.parent !== "0" && !isTop(o.parentType) && subType(f)) || defaultType(f);
        f.dataset.typePicked = o.type ? "1" : "";
        f.elements.assignee.value = o.assignee || "";
        choose(f.elements.priority, o.priority);
        const sp = o.inSprint && [...f.elements.sprint.options].find((x) => x.value === o.inSprint || x.dataset.id === o.inSprint);
        if (sp) sp.selected = true;
        setParent(o.parent && o.parent !== "0" ? o.parent : "", o.parentLabel, o.parentType);
        wantState = o.status || "";
        syncStates();
        d.querySelector(".f-link").hidden = !o.linkTo;
        f.elements.link_type.value = o.linkTo ? o.linkType || "relates_to" : "";
        d.querySelector("[data-create-link-to]").textContent = o.linkLabel || o.linkTo || "";
        const h = d.querySelector("[data-dlg-title]");
        h.textContent = o.title || h.dataset.default;
        foldIssue(f, storage(MORE) === "1");
        screens = new Map();
        delete f.dataset.screen;
        applyScreen(f);
      },
      async submit(f) {
        const missing = missingRequired(f);
        if (missing) {
          foldIssue(f, true);
          throw new Error(T("js.app.field_required", missing));
        }
        try {
          const made = await createIssue(f, o.linkTo);
          if (made.project) storage(LAST_PROJECT, made.project);
          return made;
        } catch (e) {
          if (!e.cancelled) foldIssue(f, true); // the refusal may be about a folded field
          throw e;
        }
      },
    });
    if (t) {
      const add = o.linkTo && from.closest("details.yt-add");
      if (add) { // an open link form would reopen the issue picker after the reload
        add.open = false;
        back.unshift("[data-unfold=link]");
      }
      // settings pages hold unsaved input
      if (!main.querySelector("[data-settings]")) await refresh();
      if (o.parent && isSub(t.type) && !t.notes.length) say(T("js.app.subtask_created")); else announceCreated(t);
    }
    if (!document.activeElement || document.activeElement === document.body) {
      const el = back.map((q) => document.querySelector(q)).find(Boolean);
      if (el) el.focus({ preventScroll: true });
    }
    return t;
  }
  creators.issue = newIssue;
  async function newRelease(project) {
    const d = document.getElementById("dlg-release");
    return formDialog(d, {
      focus: "input[name=name]",
      prepare(f) {
        const p = project || new URLSearchParams(location.search).get("project");
        if (p && f.elements.project.querySelector('[value="' + CSS.escape(p) + '"]')) f.elements.project.value = p;
      },
      submit(f) {
        const b = {};
        new FormData(f).forEach((x, k) => { b[k] = String(x).trim(); });
        const key = b.project;
        delete b.project;
        return api("POST", "/api/v1/projects/" + encodeURIComponent(key) + "/versions", b);
      },
    });
  }
  creators.release = async (btn) => {
    if (!await newRelease(btn && btn.dataset ? btn.dataset.project : "")) return;
    say(T("js.app.release_created"));
    refresh();
  };
  const slug = (v, sep) => v.toLowerCase().replace(/[^a-z0-9._-]+/g, sep).replace(/^[^a-z0-9]+|[-_]+$/g, "");
  const keyedDialog = (id, o) => formDialog(document.getElementById(id), {
    focus: "input[name=" + (o.focus || "name") + "]",
    prepare(f) {
      const key = f.querySelector("[data-key-from]");
      if (key) {
        key.dataset.touched = "";
        key.oninput = () => { key.dataset.touched = "1"; };
        f.elements[key.dataset.keyFrom].oninput = (e) => { if (!key.dataset.touched) key.value = slug(e.target.value, "-"); };
      }
      if (o.prepare) o.prepare(f);
    },
    submit: (f) => {
      const d = {};
      new FormData(f).forEach((v, k) => { d[k] = String(v).trim(); });
      return o.submit(d);
    },
  });
  async function listOwners(f) {
    const sel = f.elements.owner;
    sel.length = 1;
    const users = await apiAll("/api/v1/users");
    sel.length = 1;
    for (const u of users) {
      if (u.kind !== "owner" && !u.disabled) {
        const key = u.kind === "agent" ? u.author : u.username;
        sel.add(new Option(u.name && u.name !== key ? u.name + " (" + key + ")" : key, u.username));
      }
    }
  }
  const newProject = () => keyedDialog("dlg-project", {
    prepare: (f) => { listOwners(f).catch((e) => say(e.message, true)); },
    submit: (d) => {
      // a simple project has columns of its own; the full mode then uses the default workflow
      if (d.mode === "simple") delete d.workflow_id;
      else d.workflow_id = Number(d.workflow_id);
      return api("POST", "/api/v1/projects", d);
    },
  });
  creators.filter = async (btn) => {
    const q = main.querySelector("input[name=jql]");
    const jql = btn.dataset.jql !== undefined ? btn.dataset.jql : q ? q.value.trim() : "";
    const d = document.getElementById("dlg-filter");
    const x = await formDialog(d, {
      focus: "input[name=name]",
      prepare(f) { f.elements.jql.value = jql; },
      async submit(f) {
        if (!await TBJql.checkField(f.elements.jql, () => f.requestSubmit())) throw new Error("");
        const b = {};
        new FormData(f).forEach((v, k) => { b[k] = String(v).trim(); });
        return api("POST", "/api/v1/filters", b);
      },
    });
    if (x) { say(T("js.app.filter_saved")); refresh(); }
  };
  creators.sprint = async (btn) => {
    const sp = await newSprint();
    if (!sp) return;
    if (btn && btn.dataset.task) {
      await ack((x) => api("PATCH", "/api/v1/issues/" + btn.dataset.task, { sprint: String(sp.id), ...x })).catch((e) => { if (!e.cancelled) say(e.message, true); });
      refresh();
      return;
    }
    if (document.querySelector("[data-plan]")) { location.href = "/sprints/plan?sprint=" + sp.id; return; }
    say(T("js.app.sprint_planned"));
    refresh();
  };

  async function api(method, url, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    const r = await TBErr.fetch(url, opt);
    if (method !== "GET") writes++;
    if (r.status === 401) throw TBErr.signedOut(); // the cookie expired or the token changed: the page stays
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(TBErr.text(r, data));
      err.status = r.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  async function apiAll(url) {
    const items = [];
    let cursor = "";
    for (;;) {
      const page = await api("GET", url + (url.includes("?") ? "&" : "?") + "limit=500" + (cursor ? "&cursor=" + encodeURIComponent(cursor) : ""));
      items.push(...(page.items || []));
      if (!page.has_more || !page.next_cursor) return items;
      cursor = page.next_cursor;
    }
  }

  // pages with their own state over the server markup (issue.js): refresh calls them around the #main swap
  const hooks = [];
  // the filters and the grouping of a list, and the actions of a row on a phone: one press, kept across refreshes
  const panel = (id, open) => {
    const el = document.getElementById(id), b = main.querySelector('[data-panel-toggle="' + id + '"]');
    if (!el || !b) return;
    el.hidden = !open;
    b.setAttribute("aria-expanded", open ? "true" : "false");
  };
  main.addEventListener("click", (e) => {
    const b = e.target.closest("[data-panel-toggle]");
    if (b) { panel(b.dataset.panelToggle, b.getAttribute("aria-expanded") !== "true"); return; }
    const m = e.target.closest("[data-row-more]");
    if (m) m.setAttribute("aria-expanded", m.closest("li.row").classList.toggle("acts-open") ? "true" : "false");
  });
  hooks.push({
    save() {
      return { panels: [...main.querySelectorAll("[data-panel-toggle]")].map((b) => [b.dataset.panelToggle, b.getAttribute("aria-expanded") === "true"]),
        rows: [...main.querySelectorAll("li.row.acts-open")].map((li) => li.dataset.id) };
    },
    restore(st) {
      for (const [id, open] of st.panels) panel(id, open);
      for (const id of st.rows) {
        const b = main.querySelector('li.row[data-id="' + id + '"] [data-row-more]');
        if (b) b.click();
      }
    },
  });

  function closeSprintEdit(det, quiet) {
    if (!det) return;
    det.open = false;
    resetEdit(det.querySelector("form"));
    const pen = det.closest("article.sprint").querySelector("button[data-sprint-edit-open]");
    if (pen) {
      pen.setAttribute("aria-expanded", "false");
      if (!quiet) pen.focus();
    }
  }
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    const det = e.target.closest && e.target.closest(".sprint header details.rel-edit[open]");
    if (det) { e.preventDefault(); closeSprintEdit(det); }
  });

  // A page loaded while a write passed may carry the old updated_at (a false 409), so it is read again.
  let writes = 0;

  // Waits while the person is busy; after IDLE_MS refreshes around what is open. owed marks what was put off.
  const IDLE_MS = 5 * 60 * 1000;
  let owed = false, lastInput = Date.now();
  for (const ev of ["pointerdown", "keydown", "input", "wheel"]) document.addEventListener(ev, () => { lastInput = Date.now(); }, { capture: true, passive: true });
  const quiet = (ms) => Date.now() - lastInput >= ms;
  const inDrag = () => dragging || main.querySelector(".dragging");
  const selectOpen = () => { try { return !!main.querySelector("select:open"); } catch (_) { return false; } }; // not every browser knows :open
  // a swap would wipe the ticked rows and the workflow editor
  const pinnedErr = () => [...main.querySelectorAll(".jql-err.pinned:not([hidden])")].some((e) => !e.closest("details:not([open])"));
  const pinned = () => main.querySelector("[data-settings], input.pick:checked") || pinnedErr();
  const held = () => inDrag() || (typing() && (pinned() || !quiet(IDLE_MS)));

  function openPlace() {
    const pop = main.querySelector(".yt-fields .fr > .yt-pop");
    if (pop) return [pop.parentElement, '.yt-fields .fr[data-field="' + pop.parentElement.dataset.field + '"]'];
    const at = main.querySelector(".cl-edit-in:focus"), li = at && at.closest("li[data-cl-id]");
    return li ? [li, 'li[data-cl-id="' + CSS.escape(li.dataset.clId) + '"]'] : null;
  }
  // The open control and its ancestors are kept, with their old data-updated, so a choice cannot overwrite silently.
  function swapMain(fresh) {
    const place = openPlace();
    const pairs = [];
    let a = place && place[0], b = place && fresh.querySelector(place[1]);
    for (; a && b && a !== main && b !== fresh && a.tagName === b.tagName; a = a.parentElement, b = b.parentElement) pairs.push([a, b]);
    if (!place || a !== main || b !== fresh) { main.innerHTML = fresh.innerHTML; return; }
    for (const [cur, next] of pairs) {
      while (cur.previousSibling) cur.previousSibling.remove();
      while (cur.nextSibling) cur.nextSibling.remove();
      while (next.previousSibling) cur.parentNode.insertBefore(next.parentNode.firstChild, cur);
      while (next.nextSibling) cur.parentNode.append(next.nextSibling);
    }
    owed = true; // the open place itself is still old
  }

  // auto: not asked for by the person. If they open something during the request, drop the answer and re-read later
  async function refresh(auto) {
    if (selfKept()) return;
    let r, html;
    for (;;) {
      const seen = writes;
      try { r = await TBErr.fetch(location.href, { cache: "no-store" }); } catch (e) { return; }
      if (r.redirected && new URL(r.url).pathname === "/login") { TBErr.signedOut(); return; }
      // 400 is a page with a query it could not parse; other refusals do not replace the page
      if (!r.ok && r.status !== 400) { TBErr.banner("stale", T("js.app.err_stale") + " " + TBErr.text(r)); return; }
      TBErr.hide("stale");
      html = await r.text();
      if (seen === writes) break;
    }
    const doc = new DOMParser().parseFromString(html, "text/html");
    const fresh = doc.getElementById("main");
    if (!fresh) return;
    if (auto === true ? held() : inDrag() || (selectOpen() && !quiet(IDLE_MS))) { owed = true; return; }
    // the project changed its mode: the other board has its own header and scripts
    if (document.body.classList.contains("simple") !== doc.body.classList.contains("simple")) { location.reload(); return; }
    owed = false;
    stale(false);
    const open = [...main.querySelectorAll("details[open]")].map(detailsKey);
    const typed = dirtyFields();
    const notes = [...main.querySelectorAll("form > .conflict")].map((p) => [formKey(p.parentElement), p]);
    const sets = seenSets();
    const board = main.querySelector(".board");
    const left = board ? board.scrollLeft : 0, top = board ? board.scrollTop : 0;
    const kept = hooks.map((h) => h.save());
    const focus = document.activeElement, at = focusedField(focus);
    swapMain(fresh);
    snapshot(main);
    hooks.forEach((h, i) => h.restore(kept[i]));
    // the board scrolls on its own: without this a refresh jumps back to its start
    const nb = (left || top) && main.querySelector(".board");
    if (nb) { nb.scrollLeft = left; nb.scrollTop = top; }
    for (const d of main.querySelectorAll("details")) if (open.includes(detailsKey(d))) d.open = true;
    restoreFields(typed);
    for (const [key, p] of notes) {
      const f = formBy(key);
      if (f && [...f.elements].some(isDirty)) showNote(f, p);
    }
    noteSets(sets);
    if (focus.isConnected && focus !== document.body) focus.focus({ preventScroll: true });
    else if (at && document.activeElement === document.body) refocusField(at);
    document.title = doc.title;
    const made = doc.getElementById("dlg-issue");
    if (made && !issueDlg.open) issueDlg.innerHTML = made.innerHTML;
    for (const sel of ["header.top nav", "header.top .bell"]) {
      const cur = document.querySelector(sel), next = doc.querySelector(sel);
      if (cur && next && !cur.querySelector("details[open]")) cur.innerHTML = next.innerHTML;
      if (cur && next && next.hasAttribute("aria-label")) cur.setAttribute("aria-label", next.getAttribute("aria-label"));
    }
  }

  // a page has many "Edit" with the same class
  function detailsKey(d) {
    const diff = d.closest("[data-diff]");
    if (diff) return d.className + "|" + diff.dataset.diff;
    const own = d.parentElement && d.parentElement.closest("[data-sprint], [data-entry], [data-id], [data-version], [data-task]");
    const id = own ? [...own.attributes].filter((a) => a.name.startsWith("data-")).map((a) => a.name + "=" + a.value).join("&") : "";
    return d.className + "|" + id;
  }

  function fieldValue(el) {
    if (el.type === "checkbox" || el.type === "radio") return el.checked ? "1" : "0";
    if (el.tagName === "SELECT" && el.multiple) return [...el.options].filter((o) => o.selected).map((o) => o.value).join(",");
    return el.value;
  }
  // A field is changed only if it differs from this snapshot; empty fields and a JQL query would stall the refresh.
  const fieldSel = "input, textarea, select";
  function snapshot(root) {
    for (const el of root.querySelectorAll(fieldSel)) el.dataset.init = fieldValue(el);
  }
  snapshot(main);
  // these never count as changed
  const saveOnChange = "select[data-status-of], select[data-priority-of], select[data-sprint-of], select[data-filter-pick]";
  function isDirty(el) {
    if (el.matches(saveOnChange) || el.type === "hidden" || el.matches("input.pick") || (el.form && el.form.matches("form[data-autosubmit]") && !el.matches("[data-jql-suggest]"))) return false;
    return el.dataset.init !== undefined && fieldValue(el) !== el.dataset.init;
  }

  // an open comment editor is the same form as the hidden one
  function formKey(form) {
    const c = form.cloneNode(false);
    c.hidden = false;
    return c.outerHTML;
  }
  const formBy = (key) => [...main.querySelectorAll("form")].find((x) => formKey(x) === key);
  function commentEditing(form, on) {
    form.hidden = !on;
    form.closest("li.entry").querySelector(".entry-text").hidden = on;
  }

  // a re-read does not change it
  const seenValue = (el) => (el.dataset.seen !== undefined ? el.dataset.seen : el.defaultValue);
  // changed fields plus if_seen: another field edited elsewhere stays, the same one answers 409
  function editedForm(form) {
    const d = {}, seen = {};
    for (const el of form.elements) {
      if (!el.name || !isDirty(el)) continue;
      d[el.name] = el.value.trim();
      seen[el.name] = seenValue(el);
    }
    if (Object.keys(d).length) d.if_seen = seen;
    return d;
  }
  // A re-read changes the others' set under the typed one, so say what changed. note.seen is the set before the swap.
  const setBox = "input[data-member], input[data-grant]";
  function boxStates(form) {
    const label = (c) => c.getAttribute("aria-label") || c.closest("label").textContent.replace(/\s+/g, " ").trim();
    return new Map([...form.querySelectorAll(setBox)].map((c) => [c.name, { on: c.checked, mine: isDirty(c), label: label(c) }]));
  }
  function seenSets() {
    return [...main.querySelectorAll("form")].filter((f) => f.querySelector(setBox) && [...f.elements].some(isDirty)).map((f) => {
      const note = f.querySelector(":scope > .conflict");
      return [formKey(f), (note && note.seen) || boxStates(f)];
    });
  }
  function noteSets(sets) {
    for (const [key, seen] of sets) {
      const f = formBy(key);
      if (!f || ![...f.elements].some(isDirty)) continue;
      const now = boxStates(f), on = [], off = [];
      for (const [name, b] of now) if (!b.mine && b.on !== !!(seen.get(name) || {}).on) (b.on ? on : off).push(b.label);
      for (const [name, b] of seen) if (b.on && !now.has(name)) off.push(b.label);
      const diff = [off.length && T("js.app.seen_off", off.join(", ")), on.length && T("js.app.seen_on", on.join(", "))].filter(Boolean).join("; ");
      const note = f.querySelector(":scope > .conflict");
      if (note && note.diff === diff) continue;
      if (diff) showNote(f, Object.assign(conflictNote(T("js.app.conflict_changes", diff)), { seen, diff }));
      else if (note && note.diff) note.remove();
    }
  }
  function conflictNote(text) {
    const p = document.createElement("p");
    p.className = "conflict";
    p.setAttribute("role", "alert");
    p.textContent = text;
    return p;
  }

  function resetEdit(form) {
    form.reset();
    for (const el of form.elements) delete el.dataset.seen;
    for (const p of form.querySelectorAll(":scope > .conflict")) p.remove();
  }
  function showNote(form, p) {
    for (const old of form.querySelectorAll(":scope > .conflict")) old.remove();
    form.append(p);
    if (form.dataset.form === "comment-edit") form.closest("li.entry").querySelector(".entry-text").hidden = false;
  }
  // empty when ours matches theirs
  function conflictText(form) {
    const out = [];
    for (const el of form.elements) {
      if (!el.name || !isDirty(el) || el.dataset.seen === undefined || el.dataset.seen === el.defaultValue) continue;
      const label = el.getAttribute("aria-label") || (el.closest("label") || el).textContent.trim();
      const v = el.defaultValue.trim();
      out.push(T("js.app.conflict_field", label, v.length > 120 ? v.slice(0, 119) + "…" : v || "—"));
    }
    if (!out.length) return "";
    const cancel = form.querySelector("[data-sprint-edit-cancel], [data-version-edit-cancel], [data-comment-cancel]");
    return out.join(" ") + " " + T(cancel ? "js.app.conflict_cancel" : "js.app.conflict_again");
  }
  // saving again overwrites knowingly
  async function keepTyped(send, form) {
    const key = formKey(form);
    for (let again = false; ; again = true) {
      const f = formBy(key) || form;
      try {
        const res = await send(f);
        if (f !== form) resetEdit(f);
        return res;
      } catch (e) {
        if (!e.data || e.data.code !== "err.conflict.seen") throw e;
        await refresh().catch(() => {});
        const now = formBy(key);
        // ours went over theirs, so saving again undoes nothing of theirs
        const text = now && (e.data.changes
          ? (now !== f && [...now.elements].some(isDirty) ? T("js.app.conflict_changes", e.data.changes.join("; ")) : "")
          : conflictText(now));
        if (now) for (const el of now.elements) if (now !== f) delete el.dataset.seen;
        if (!text) { if (again || !now || now === f) throw e; continue; }
        e.message = text;
        const { seen, diff } = now.querySelector(":scope > .conflict") || {};
        showNote(now, Object.assign(conflictNote(text), { seen, diff }));
        throw e;
      }
    }
  }

  // a re-read leaves them alone, or a typed name of a new sprint would vanish
  function dirtyFields() {
    const out = [];
    for (const el of main.querySelectorAll(fieldSel)) {
      if (!el.name || !el.form || !isDirty(el)) continue;
      out.push({ form: formKey(el.form), name: el.name, value: el.value, checked: el.checked, seen: seenValue(el) });
    }
    return out;
  }
  // Without a selected attribute the browser picks the first option, whose defaultSelected is false.
  function selectChanged(el) {
    if (el.multiple) return [...el.options].some((o) => o.selected !== o.defaultSelected);
    const def = [...el.options].findIndex((o) => o.defaultSelected);
    return el.selectedIndex !== (def < 0 ? 0 : def);
  }
  // the swap replaced the field with a new node
  function focusedField(el) {
    if (!main.contains(el) || !el.name || !el.form || !el.matches("textarea, input[type=text], input:not([type])")) return null;
    return { form: formKey(el.form), name: el.name, sel: [el.selectionStart, el.selectionEnd] };
  }
  function refocusField(f) {
    const form = formBy(f.form);
    const el = form && form.elements[f.name];
    if (!el || !el.setSelectionRange) return;
    el.focus({ preventScroll: true });
    el.setSelectionRange(f.sel[0], f.sel[1]);
  }
  function restoreFields(list) {
    for (const f of list) {
      const form = formBy(f.form);
      const el = form && form.elements[f.name];
      if (!el || el instanceof RadioNodeList) continue;
      if (el.type === "checkbox" || el.type === "radio") el.checked = f.checked;
      else el.value = f.value;
      el.dataset.seen = f.seen;
      if (form.dataset.form === "comment-edit") commentEditing(form, true);
      const d = el.closest("details");
      if (d) d.open = true;
    }
  }

  // unknown labels answer 400 unknown_labels: ask, then repeat with create_labels
  function withLabels(send, body) {
    return send(body).catch(async (e) => {
      const miss = e.data && e.data.unknown_labels;
      if (!miss || !miss.length) throw e;
      if (!await yes(T("js.app.new_labels", miss.join(", ")))) throw e;
      return send(Object.assign({}, body, { create_labels: true }));
    });
  }

  // "#number" when the markup has no key
  function handleOf(id) {
    const n = document.querySelector('[data-id="' + id + '"][data-handle]');
    return n ? n.dataset.handle : "#" + id;
  }

  // warn-mode warnings of a 409 (unmet, failures[].unmet in a batch); null for a version conflict or a hard refusal
  function unmetOf(e) {
    const d = e.status === 409 && e.data;
    if (!d) return null;
    const rows = [];
    const add = (who, list) => list.forEach((u) => rows.push({ who, label: u.label, items: u.items, ext: String(u.field).startsWith("ext:") }));
    if (Array.isArray(d.unmet) && d.unmet.length) add("", d.unmet);
    const fails = d.failures || [];
    if (fails.some((f) => !(f.unmet && f.unmet.length))) return null;
    for (const f of fails) add(handleOf(f.id), f.unmet);
    return rows.length ? rows : null;
  }

  function confirmUnmet(rows) {
    return new Promise((resolve) => {
      const prev = document.activeElement;
      const n = rows.reduce((a, r) => a + r.items.length, 0);
      const mk = (tag, cls, text) => { const x = document.createElement(tag); if (cls) x.className = cls; if (text != null) x.textContent = text; return x; };
      const wrap = mk("dialog"), box = mk("div", "box"), title = mk("h3", "", rows.some((r) => r.ext) ? T("js.app.ack_warn_title") : Tn("js.app.ack_title", n));
      wrap.id = "ack-dialog";
      wrap.setAttribute("role", "dialog");
      wrap.setAttribute("aria-modal", "true");
      wrap.setAttribute("aria-labelledby", "ack-title");
      title.id = "ack-title";
      box.append(title);
      for (const r of rows) {
        const head = (r.who ? r.who + " · " : "") + r.label;
        if (head) box.append(mk("p", "ack-head", head));
        const ul = mk("ul", "ack-items");
        r.items.forEach((x) => ul.append(mk("li", "", x)));
        box.append(ul);
      }
      const acts = mk("div", "ack-acts");
      const no = mk("button", "", T("js.app.ack_cancel")), yes = mk("button", "primary", T("js.app.ack_go"));
      no.type = yes.type = "button";
      no.dataset.ackNo = "";
      yes.dataset.ackYes = "";
      acts.append(no, yes);
      box.append(acts);
      wrap.append(box);
      const close = (v) => {
        document.removeEventListener("keydown", onKey, true);
        wrap.remove();
        if (prev && prev.isConnected) prev.focus();
        resolve(v);
      };
      const onKey = (e) => {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(false); }
        else if (e.key === "Tab") { // focus stays in the dialog
          e.preventDefault();
          (document.activeElement === no ? yes : no).focus();
        }
        else if (e.key !== "Enter" && e.key !== " ") e.stopPropagation(); // page keys are off under the dialog
      };
      document.addEventListener("keydown", onKey, true);
      no.addEventListener("click", () => close(false));
      yes.addEventListener("click", () => close(true));
      wrap.addEventListener("mousedown", (e) => { if (e.target === wrap) close(false); });
      document.body.append(wrap);
      wrap.showModal(); // the top layer puts it above an open modal dialog
      no.focus();
    });
  }

  // a move an extension refused: one issue, or a batch in which every failure is such a refusal
  function refusedOf(e) {
    const d = e.data;
    if (!d) return null;
    if (d.refused) return { to: d.to, event: d.event, simple: d.simple, rows: d.refused.map((r) => ({ who: "", ...r })) };
    const fails = d.failures || [];
    if (!fails.length || fails.some((f) => !f.refused)) return null;
    const rows = [];
    for (const f of fails) f.refused.forEach((r) => rows.push({ who: handleOf(f.id), ...r }));
    return { to: fails[0].to, event: fails[0].event, simple: document.body.classList.contains("simple"), rows };
  }

  function refusedTitle(x) {
    if (x.event === "create") return T("js.app.refused_create");
    if (x.event === "sprint.leave") return T("js.app.refused_leave", x.to);
    return T(x.simple ? "js.app.refused_simple" : "js.app.refused_title", x.to);
  }

  // stays until it is read; the text is the extension's own
  function showRefused(x) {
    return new Promise((resolve) => {
      const prev = document.activeElement;
      const mk = (tag, cls, text) => { const n = document.createElement(tag); if (cls) n.className = cls; if (text != null) n.textContent = text; return n; };
      const wrap = mk("dialog"), box = mk("div", "box"), title = mk("h3", "", refusedTitle(x));
      wrap.id = "ack-dialog";
      wrap.dataset.refused = "";
      wrap.setAttribute("role", "alertdialog");
      wrap.setAttribute("aria-modal", "true");
      wrap.setAttribute("aria-labelledby", "ack-title");
      title.id = "ack-title";
      box.append(title);
      for (const r of x.rows) {
        if (x.simple) { box.append(mk("p", "refused-only", (r.who ? r.who + " · " : "") + r.text)); continue; }
        box.append(mk("p", "ack-head", (r.who ? r.who + " · " : "") + r.name));
        const ul = mk("ul", "ack-items");
        ul.append(mk("li", "", r.text));
        box.append(ul);
      }
      const acts = mk("div", "ack-acts"), ok = mk("button", "primary", T("js.app.refused_ok"));
      ok.type = "button";
      ok.dataset.ackOk = "";
      acts.append(ok);
      box.append(acts);
      wrap.append(box);
      const close = () => {
        document.removeEventListener("keydown", onKey, true);
        wrap.remove();
        if (prev && prev.isConnected) prev.focus();
        resolve();
      };
      const onKey = (e) => {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(); }
        else if (e.key === "Tab") e.preventDefault();
        else if (e.key !== "Enter" && e.key !== " ") e.stopPropagation();
      };
      document.addEventListener("keydown", onKey, true);
      ok.addEventListener("click", close);
      document.body.append(wrap);
      wrap.showModal();
      ok.focus();
    });
  }

  function stopped(message, refused) {
    const c = new Error(message);
    c.cancelled = true;
    c.refused = refused;
    return c;
  }

  // a refusal by the person is an error with cancelled, which run does not show
  async function ack(send) {
    let extra = {};
    for (;;) {
      try {
        return await send(extra);
      } catch (e) {
        const no = refusedOf(e);
        if (no) {
          await showRefused(no);
          throw stopped(e.message, true);
        }
        const rows = !extra.ack_warnings && unmetOf(e);
        if (!rows) throw e;
        if (!(await confirmUnmet(rows))) throw stopped(T("js.app.ack_cancelled"));
        extra = { ack_warnings: true };
      }
    }
  }

  // Disabled while the request runs; remembered for the length of the event, run takes it synchronously.
  let trigger = null;
  function remember(el) { trigger = el; setTimeout(() => { if (trigger === el) trigger = null; }); }
  document.addEventListener("submit", (e) => {
    remember(e.submitter || e.target.querySelector("button:not([type=button])"));
  }, true);
  document.addEventListener("click", (e) => {
    const b = e.target.closest && e.target.closest("button");
    if (b && !(b.type === "submit" && b.form)) remember(b); // the submit listener remembers a form's button
  }, true);
  document.addEventListener("change", (e) => {
    if (e.target.matches && e.target.matches("select[data-status-of], select[data-sprint-of], select[data-priority-of]")) remember(e.target);
  }, true);
  // the old node is gone: match by all data attributes and name, then by the first (toggles keep state in the second)
  function selectorsOf(el) {
    const tag = el.tagName.toLowerCase();
    const attrs = [...el.attributes].filter((a) => a.name.startsWith("data-") || a.name === "name")
      .map((a) => "[" + a.name + '="' + CSS.escape(a.value) + '"]');
    if (attrs.length) return [tag + attrs.join(""), tag + attrs[0]];
    if (el.form) return selectorsOf(el.form).map((f) => f + " " + tag + ":not([type=button])");
    return [];
  }
  // returns a function that enables it again and restores the focus
  function busy(el) {
    if (!el || el.disabled) return () => {};
    const focused = document.activeElement === el;
    const sels = focused ? selectorsOf(el) : [];
    el.disabled = true; // disabled drops the focus, restored at the end
    el.setAttribute("aria-busy", "true");
    return () => {
      el.disabled = false;
      el.removeAttribute("aria-busy");
      if (!focused) return;
      // the person moved to another field
      const now = document.activeElement;
      if (now && now !== document.body && now !== el && now.isConnected) return;
      let t = el.isConnected ? el : null;
      for (const q of sels) { if (t) break; t = document.querySelector(q); }
      if (t && !t.disabled && document.activeElement !== t) t.focus({ preventScroll: true });
    };
  }

  // menus of the header and of the board are <details>: closed by Escape, a press or focus outside, or a choice
  const openMenus = () => document.querySelectorAll("details.menu[open]");
  const outside = (d, el) => el && !d.contains(el) && !el.closest("dialog");
  document.addEventListener("click", (e) => {
    for (const d of openMenus()) if (outside(d, e.target)) d.open = false;
    const pick = e.target.closest("header.top .me :is([data-command-open], [data-keys-help])");
    if (!pick) return;
    // whatever opens next returns the focus to the menu's button, not to a hidden item
    pick.closest("details").open = false;
    pick.closest("details").querySelector("summary").focus();
  }, true);
  document.addEventListener("focusout", (e) => {
    for (const d of openMenus()) if (d.contains(e.target) && outside(d, e.relatedTarget)) d.open = false;
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || e.defaultPrevented) return;
    for (const d of openMenus()) {
      d.open = false;
      d.querySelector("summary").focus();
      e.preventDefault();
    }
  });

  // the phone header of the full mode hides the search field behind a button
  const full = document.querySelector("header.top.f");
  if (full) {
    full.addEventListener("click", (e) => {
      if (!e.target.closest("[data-find-toggle]")) return;
      full.classList.add("finding");
      full.querySelector(".search input").focus();
    });
    full.addEventListener("focusout", (e) => {
      if (e.target.closest(".search") && !e.target.value) full.classList.remove("finding");
    });
  }

  // at medium width the header wraps its menu to a second row
  const head = document.querySelector("header.top");
  if (head && window.ResizeObserver) {
    new ResizeObserver(() => {
      const sticky = getComputedStyle(head).position === "sticky";
      document.documentElement.style.setProperty("--top-offset", (sticky ? head.offsetHeight : 0) + "px");
    }).observe(head);
  }

  // No re-read on 409, the typed text would be lost. The form is reset after success, or refresh() would see it unsaved.
  function run(p, ok) {
    const from = trigger;
    const done = busy(trigger);
    trigger = null;
    const form = submitted;
    submitted = null;
    return p.then((res) => {
      if (ok) say(ok);
      if (form && form.isConnected) {
        form.reset();
        if (form.contains(document.activeElement)) document.activeElement.blur(); // a focused field holds back the refresh
        if (form.closest(".yt-pop") && window.TBIssue) TBIssue.closePop(false);
      }
      return refresh().then(() => res);
    }).catch((e) => {
      // the select would show the choice instead of the server's value
      // after a refusal the page may show a move that did not happen
      if (e.cancelled) return e.refused || (from && from.matches && from.matches("select")) ? refresh() : undefined;
      say(e.message, true);
      if (e.status !== 409) return refresh();
    }).finally(done);
  }

  // run() takes it synchronously, so this listener must run before every submit handler
  let submitted = null;
  main.addEventListener("submit", (e) => {
    const f = e.target;
    submitted = f;
    setTimeout(() => { if (submitted === f) submitted = null; }, 0);
  }, true);

  // without a mark the board would freeze silently
  let skipped = 0;
  // a swap would lose the file and the selection
  const selfKept = () => !!main.querySelector("[data-import], [data-code]");
  function stale(on) {
    let b = document.getElementById("stale");
    if (!on) {
      skipped = 0;
      if (b) b.hidden = true;
      return;
    }
    if (!b) {
      b = document.createElement("button");
      b.type = "button";
      b.id = "stale";
      b.textContent = T("js.app.stale");
      b.title = T("js.app.stale_hint");
      b.style.cssText = "position:fixed;right:16px;bottom:16px;z-index:11;font-size:13px;padding:6px 12px;border-radius:6px;" +
        "background:#fff3bf;color:#5c3c00;border:1px solid #f08c00;cursor:pointer";
      b.addEventListener("click", () => refresh());
      document.body.append(b);
    }
    b.hidden = false;
  }

  // two ticks in a row (30 s) skipped for input mark the page as not refreshing
  function typing() {
    if (selectOpen()) return true;
    if (pinnedErr()) return true;
    if (document.querySelector(".combo, .yt-cmd")) return true; // a sprint picker or the command window is open
    if (main.querySelector("[data-settings]")) return true; // the workflow editor lives in the page only
    if (main.querySelector("details.rel-edit[open]")) return true;
    // a focused list is not input (focus returns to it after a status change)
    const a = document.activeElement;
    if (a && (a.tagName === "TEXTAREA" || (a.tagName === "INPUT" && !/^(checkbox|radio|button|submit|hidden)$/.test(a.type)))) return true;
    if (a && a.tagName === "SELECT" && isDirty(a)) return true;
    if (main.querySelector(".yt-pop, [data-editing], .cl-edit-in[data-conflict]")) return true;
    if (main.querySelector("details.edit[open], details.menu[open]")) return true;
    if (main.querySelector("input.pick:checked")) return true;
    return dirtyFields().length > 0; // typed and not saved
  }
  setInterval(() => {
    if (document.hidden || inDrag() || selfKept()) return;
    if (held()) {
      owed = true;
      if (++skipped >= 2) stale(true);
      return;
    }
    refresh(true);
  }, 15000);
  // a second of quiet, so a page is not swapped in the middle of a click
  setInterval(() => {
    if (!owed || document.hidden || !quiet(1000) || inDrag() || typing()) return;
    owed = false;
    refresh(true);
  }, 1000);

  function taskID() {
    const el = main.querySelector("[data-task]");
    return el ? el.dataset.task : null;
  }

  function formJSON(form) {
    const out = {};
    new FormData(form).forEach((v, k) => { out[k] = typeof v === "string" ? v.trim() : v; });
    if ("tags" in out) out.tags = out.tags ? [out.tags] : [];
    return out;
  }

  function changedFields(form) {
    const out = {};
    for (const el of form.elements) {
      if (!el.name) continue;
      let changed;
      if (el.tagName === "SELECT") changed = selectChanged(el);
      else if (el.type === "checkbox" || el.type === "radio") changed = el.checked !== el.defaultChecked;
      else changed = el.value !== el.defaultValue;
      if (changed) out[el.name] = typeof el.value === "string" ? el.value.trim() : el.value;
    }
    return out;
  }

  function plainForm(form) {
    const d = {};
    new FormData(form).forEach((v, k) => { d[k] = String(v).trim(); });
    return d;
  }
  main.addEventListener("click", async (e) => {
    const ed = e.target.closest("button[data-comment-edit]");
    if (ed) {
      e.preventDefault();
      const li = ed.closest("li.entry");
      commentEditing(li.querySelector("form[data-form=comment-edit]"), true);
      li.querySelector("form[data-form=comment-edit] textarea").focus();
      return;
    }
    const cancel = e.target.closest("button[data-comment-cancel]");
    if (cancel) {
      e.preventDefault();
      const li = cancel.closest("li.entry");
      const f = li.querySelector("form[data-form=comment-edit]");
      resetEdit(f);
      commentEditing(f, false);
      return;
    }
    const editOpen = e.target.closest("button[data-sprint-edit-open]");
    if (editOpen) {
      e.preventDefault();
      const det = editOpen.closest("article.sprint").querySelector("details.rel-edit");
      if (det.open) { closeSprintEdit(det); return; }
      det.open = true;
      editOpen.setAttribute("aria-expanded", "true");
      const f = det.querySelector("input");
      f.focus();
      f.select();
      return;
    }
    const editCancel = e.target.closest("button[data-sprint-edit-cancel]");
    if (editCancel) {
      e.preventDefault();
      closeSprintEdit(editCancel.closest("details.rel-edit"));
      return;
    }
    const relCancel = e.target.closest("button[data-version-edit-cancel]");
    if (relCancel) {
      e.preventDefault();
      resetEdit(relCancel.form);
      const det = relCancel.closest("details");
      det.open = false;
      det.querySelector("summary").focus();
      return;
    }
    const purge = e.target.closest("button[data-history-purge]");
    if (purge) {
      e.preventDefault();
      if (!await yes(T("js.app.purge_confirm"))) return;
      run(api("DELETE", "/api/v1/comments/" + purge.dataset.historyPurge + "/history"), T("js.app.history_erased"));
      return;
    }
    const del = e.target.closest("button[data-comment-delete]");
    if (del) {
      e.preventDefault();
      const whose = del.dataset.author === ME ? T("js.app.own_comment") : T("js.app.comment_of", del.dataset.name || del.dataset.author);
      if (!await yes(T("js.app.delete_confirm", whose))) return;
      run(api("DELETE", "/api/v1/comments/" + del.dataset.commentDelete), T("js.app.comment_deleted"));
    }
  }, true);

  main.addEventListener("click", (e) => {
    const w = e.target.closest("button[data-watch]");
    if (w) {
      e.preventDefault();
      const on = w.dataset.on === "1";
      run(api("POST", "/api/v1/issues/" + w.dataset.watch + "/watch", { watch: on }), on ? T("js.app.watching") : T("js.app.unwatched"));
      return;
    }
    const all = e.target.closest("button[data-read-all]");
    if (all) {
      e.preventDefault();
      run(api("POST", "/api/v1/notifications/read", { all: true }), T("js.app.read_all"));
      return;
    }
    const one = e.target.closest("button[data-read]");
    if (one) {
      e.preventDefault();
      run(api("POST", "/api/v1/notifications/read", { ids: [Number(one.dataset.read)] }), T("js.app.read"));
      return;
    }
    const go = e.target.closest("a[data-notif]");
    if (go && go.closest(".notif.unread")) {
      fetch("/api/v1/notifications/read", {
        method: "POST", keepalive: true, credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ ids: [Number(go.dataset.notif)] }),
      }).catch(() => {}); // following the link matters more: the notification just stays unread
    }
  }, true);

  // a non-standard X-Filename header: another site cannot send such a request
  main.addEventListener("change", async (e) => {
    const inp = e.target.closest("input[data-attach]");
    if (!inp || !inp.files.length) return;
    const files = [...inp.files];
    inp.disabled = true;
    let ok = 0;
    try {
      for (const f of files) {
        const res = await TBErr.fetch("/api/v1/issues/" + inp.dataset.attach + "/attachments", {
          method: "POST", body: f, credentials: "same-origin",
          headers: { "X-Filename": encodeURIComponent(f.name), "Content-Type": f.type || "application/octet-stream" },
        });
        if (res.status === 401) throw TBErr.signedOut();
        if (!res.ok) throw new Error("\"" + f.name + "\": " + TBErr.text(res, await res.json().catch(() => null)));
        ok++;
      }
      say(T("js.app.attached", ok));
    } catch (err) {
      say((ok ? T("js.app.attached_err", ok) : "") + err.message, true);
    } finally {
      inp.disabled = false;
      inp.value = "";
      refresh();
    }
  });
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-attach-delete]");
    if (!b) return;
    e.preventDefault();
    if (!await yes(T("js.app.att_delete", b.dataset.name))) return;
    run(api("DELETE", "/api/v1/attachments/" + b.dataset.attachDelete), T("js.app.att_deleted"));
  }, true);

  main.addEventListener("change", (e) => {
    const pick = e.target.closest("form[data-bulk-fields] select[name=cf]");
    if (!pick) return;
    const input = pick.form.elements.cf_value;
    input.value = "";
    if (document.getElementById("bulk-" + pick.value)) input.setAttribute("list", "bulk-" + pick.value);
    else input.removeAttribute("list");
  });

  // all or nothing
  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-bulk-fields]");
    if (!f) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
    if (!ids.length) return;
    const d = plainForm(f);
    const body = { ids };
    const what = [];
    // fields from the registry (fields.go): caption and kind are in data attributes
    for (const el of f.elements) {
      const v = el.name && el.name !== "cf" && el.name !== "cf_value" && d[el.name];
      if (!v) continue;
      if (el.dataset.list) { body[el.name] = v.split(",").map((x) => x.trim()).filter(Boolean); what.push(el.dataset.list + " " + body[el.name].join(", ")); continue; }
      body[el.name] = el.hasAttribute("data-clear") && /^[-—]$/.test(v) ? "" : v;
      what.push(T("js.app." + el.dataset.what, body[el.name] || T("js.app.bf_clear")));
    }
    const cf = f.elements.cf;
    if (cf && cf.value && d.cf_value) {
      const clear = /^[-—]$/.test(d.cf_value);
      const value = cf.selectedOptions[0].dataset.type === "multiselect" ? (clear ? [] : d.cf_value.split(",").map((x) => x.trim()).filter(Boolean)) : (clear ? "" : d.cf_value);
      body.fields = { [cf.value]: value };
      what.push(cf.selectedOptions[0].textContent + " → " + (clear ? T("js.app.bf_clear") : d.cf_value));
    }
    if (!what.length) { say(T("js.app.fill_one"), true); return; }
    if (!await yes(Tn("js.app.bulk_confirm", ids.length, what.join("; ")))) return;
    run(ack((x) => api("POST", "/api/v1/issues/bulk", { ...body, ...x })).catch((err) => {
      const fl = err.data && err.data.failures;
      if (fl && fl.length) err.message = T("js.app.nothing_changed") + fl.map((x) => "#" + x.id + ": " + x.error).join("; ");
      throw err;
    }), T("js.app.changed", ids.length));
  }, true);

  main.addEventListener("change", (e) => {
    const s = e.target.closest("select[data-filter-pick]");
    if (s && s.value) location.href = "/search?filter=" + encodeURIComponent(s.value);
  });
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-filter-delete]");
    if (!b) return;
    e.preventDefault();
    if (!await yes(T("js.app.filter_delete", b.dataset.name))) return;
    run(api("DELETE", "/api/v1/filters/" + b.dataset.filterDelete), T("js.app.filter_deleted"));
  }, true);
  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-release], form[data-version-edit]");
    if (!f) return;
    e.preventDefault();
    if (f.dataset.release) {
      const d = plainForm(f);
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? T("js.app.unclosed", sel.options[sel.selectedIndex].text) : "";
      if (!await yes(T("js.app.release_confirm") + what)) return;
      run(api("POST", "/api/v1/versions/" + f.dataset.release + "/release", d), T("js.app.released"));
    } else if (f.dataset.versionEdit) {
      run(keepTyped((x) => api("PATCH", "/api/v1/versions/" + x.dataset.versionEdit, editedForm(x)), f), T("js.app.release_saved"));
    }
  }, true);
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-unrelease], button[data-version-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.unrelease) {
      run(api("POST", "/api/v1/versions/" + b.dataset.unrelease + "/unrelease", {}), T("js.app.unreleased"));
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!await yes(n ? Tn("js.app.release_in_use", n) : T("js.app.release_delete"))) return;
    const q = new URLSearchParams({ confirm: n });
    run(api("DELETE", "/api/v1/versions/" + b.dataset.versionDelete + "?" + q), T("js.app.release_deleted"));
  }, true);

  main.addEventListener("submit", async (e) => {
    const f = e.target.closest("form[data-sprint-start], form[data-sprint-complete], form[data-sprint-edit]");
    if (!f) return;
    e.preventDefault();
    const edited = (x) => {
      const d = editedForm(x);
      if ("capacity" in d) d.capacity = d.capacity === "" ? 0 : Number(d.capacity);
      return d;
    };
    if (f.dataset.sprintStart) {
      run(keepTyped((x) => api("POST", "/api/v1/sprints/" + x.dataset.sprintStart + "/start", edited(x)), f), T("js.app.sprint_started"));
    } else if (f.dataset.sprintComplete) {
      const d = plainForm(f);
      const sel = f.querySelector("select[name=move_to]");
      const what = sel ? T("js.app.unclosed", sel.options[sel.selectedIndex].text) : "";
      if (sel && sel.value === "new") {
        const fd = f.dataset;
        const base = T("js.app.cont_name", fd.name);
        const ns = await newSprint({ collect: true, name: base.length <= 60 ? base : "", goal: fd.goal, capacity: fd.capacity, title: T("js.app.cont_title"), ok: T("js.app.cont_ok") });
        if (!ns) return;
        d.new_sprint = ns;
      } else if (!await yes(T("js.app.sprint_complete") + what)) return;
      run(api("POST", "/api/v1/sprints/" + f.dataset.sprintComplete + "/complete", d), T("js.app.sprint_completed")).then(adoptedNote);
    } else if (f.dataset.sprintEdit) {
      // close before the redraw, or refresh opens the form again
      run(keepTyped((x) => api("PATCH", "/api/v1/sprints/" + x.dataset.sprintEdit, edited(x)).then((r) => { closeSprintEdit(x.closest("details.rel-edit"), true); return r; }), f), T("js.app.sprint_saved"));
    }
  }, true);
  main.addEventListener("click", async (e) => {
    const wl = e.target.closest("button[data-worklog-delete]");
    if (wl) {
      e.preventDefault();
      if (!await yes(T("js.app.wl_confirm"))) return;
      if (wl.isConnected && window.TBIssue) TBIssue.closePop(false); // otherwise the refresh keeps a picker with the old list
      run(api("DELETE", "/api/v1/worklog/" + wl.dataset.worklogDelete), T("js.app.wl_deleted"));
      return;
    }
    const b = e.target.closest("button[data-sprint-task], button[data-sprint-delete]");
    if (!b) return;
    e.preventDefault();
    if (b.dataset.sprintTask) {
      const row = b.closest("li[data-at]");
      if (row && window.TBMove) TBMove.move([TBMove.item(row)], "backlog");
      else run(api("PATCH", "/api/v1/issues/" + b.dataset.sprintTask, { sprint: "" }), T("js.app.in_backlog"));
      return;
    }
    const n = Number(b.dataset.count || 0);
    if (!await yes(n ? Tn("js.app.sprint_in_use", n) : T("js.app.sprint_delete"))) return;
    const q = new URLSearchParams({ confirm: n });
    run(api("DELETE", "/api/v1/sprints/" + b.dataset.sprintDelete + "?" + q), T("js.app.sprint_deleted"));
  }, true);
  // the server applies the sprint and status rule
  let undoKey = null;
  function sayUndo(msg, undo) {
    say(msg);
    const b = document.createElement("button");
    b.type = "button";
    b.className = "toast-undo";
    b.textContent = T("js.app.undo");
    let used = false;
    const off = () => { if (undoKey) document.removeEventListener("keydown", undoKey, true); undoKey = null; toast.classList.remove("has-undo"); };
    const go = () => { if (used) return; used = true; off(); toast.className = ""; undo(); };
    b.addEventListener("click", go);
    undoKey = (e) => {
      if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.code === "KeyZ" &&
        !e.target.matches("input:not([type=checkbox]):not([type=radio]), textarea, select")) { e.preventDefault(); go(); }
    };
    document.addEventListener("keydown", undoKey, true);
    toast.append(" ", b);
    toast.classList.add("has-undo");
    clearTimeout(say.t);
    say.t = setTimeout(() => { off(); toast.className = ""; }, 10000);
  }

  // d: the data of the pick before the move
  function sprintMoved(d, sprint, t) {
    const st = t.status !== d.pickStatus ? " (" + d.pickStatusLabel + " → " + t.status_label + ")" : "";
    const msg = t.next_sprint ? T("js.app.joined_sprint", d.pickHandle, T("js.app.next_sprint")) + st
      : sprint === "" ? (d.pickSprint === "next" ? T("js.app.unmarked", d.pickHandle) : T("js.app.left_sprint", d.pickHandle, d.pickSprintName)) + st
      : T("js.app.joined_sprint", d.pickHandle, t.sprint) + st;
    // it was there already: Undo would revert an earlier move
    const now = t.next_sprint ? "next" : String(t.sprint_id || "");
    if (now === (d.pickSprint || "")) say(msg);
    else sayUndo(msg, () => undoMove([t]));
  }

  // the server takes the previous place and status from history, for all or none
  function undoMove(tasks) {
    const known = {};
    for (const t of tasks) known[t.id] = t.updated_at;
    return run(api("POST", "/api/v1/issues/undo-move", { ids: tasks.map((t) => t.id), if_updated_at: known }).catch(bulkFail), T("js.app.undone"));
  }

  function moveSprint(pick, sprint, el) {
    const d = pick.dataset, id = d.pickOf;
    const row = pick.closest("li[data-at]");
    if (window.TBMove && row && isTop(row.dataset.type) && row.dataset.at === "" && sprint) { trigger = null; return TBMove.move([TBMove.item(row)], sprint); }
    const done = busy(el || trigger);
    trigger = null;
    return ack((x) => api("PATCH", "/api/v1/issues/" + id, { sprint: sprint, ...x })).then((t) => {
      return refresh().then(() => sprintMoved(d, sprint, t));
    }).catch((e) => {
      if (e.cancelled) return refresh();
      say(e.message, true);
      if (e.status !== 409) return refresh();
    }).finally(done);
  }

  function bulkFail(e) {
    const f = e.data && e.data.failures;
    const name = (id) => { const r = main.querySelector('[data-handle][data-id="' + id + '"]'); return r ? r.dataset.handle : "#" + id; };
    if (f && f.length) e.message = T("js.app.nothing_changed") + f.map((x) => name(x.id) + ": " + x.error).join("; ");
    throw e;
  }
  function pickedIDs() { return [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value)); }

  async function bulkSprint(sprint, el) {
    let ids = pickedIDs();
    if (!ids.length) return;
    const done = busy(el);
    try {
      const before = new Map();
      if (window.TBMove) {
        let items = ids.map((id) => { const r = TBMove.rowOf(id); return r ? TBMove.item(r) : { id }; });
        if (sprint !== "backlog") {
          items = await TBMove.expandItems(items, sprint === "next" ? "next" : "0");
          ids = items.map((it) => it.id);
          if (!ids.length) { say(T("js.app.nothing_to_move")); return; }
        }
        items.forEach((it) => before.set(it.id, it.updated));
      }
      const body = { ids, sprint };
      let acked = {};
      // the dry run checks DoR too: confirm here and carry it to the real run
      const dry = await ack((x) => { acked = x; return api("POST", "/api/v1/issues/bulk", { ...body, ...x, dry_run: true }); }).catch(bulkFail);
      const lines = (dry.sprints || []).map((s) => T("js.app.dry_line", s.name, s.points_before, s.points_after) +
        (s.capacity != null ? T("js.app.dry_capacity", s.capacity) : "") + (s.velocity ? T("js.app.dry_velocity", s.velocity) : "") +
        T("js.app.dry_tasks", s.tasks_before, s.tasks_after));
      const name = sprint === "next" ? T("js.app.next_sprint") : sprint;
      const what = sprint === "backlog" ? Tn("js.app.bs_remove_q", ids.length) : Tn("js.app.bs_add_q", ids.length, name);
      if (!await yes(what + (lines.length ? "\n\n" + lines.join("\n") : ""))) return;
      const res = await api("POST", "/api/v1/issues/bulk", { ...body, ...acked }).catch(bulkFail);
      main.querySelectorAll("input.pick:checked").forEach((c) => { c.checked = false; });
      await refresh();
      const said = sprint === "backlog" ? T("js.app.bs_back", ids.length) : T("js.app.bs_added", name, ids.length);
      const changed = res.tasks.filter((t) => t.updated_at !== before.get(t.id));
      if (changed.length) sayUndo(said, () => undoMove(changed));
      else say(said);
    } catch (e) {
      if (e.cancelled) return;
      say(e.message, true);
      if (e.status !== 409) await refresh();
    } finally { done(); }
  }

  async function markNext(ids) {
    await TBMove.move(ids.map((id) => { const r = TBMove.rowOf(id); return r ? TBMove.item(r) : { id }; }), "next");
  }

  let combo = null;
  function closeCombo(focusBack) {
    if (!combo) return;
    const c = combo;
    combo = null;
    c.box.remove();
    document.removeEventListener("mousedown", c.outside, true);
    c.btn.setAttribute("aria-expanded", "false");
    if (!focusBack) return;
    let b = c.btn.isConnected ? c.btn : null;
    for (const q of c.sels) { if (b) break; b = document.querySelector(q); }
    if (b) b.focus();
  }
  const ymd = (d) => d ? d.slice(8, 10) + "." + d.slice(5, 7) : "";
  const NEW_SPRINT = "__new";
  // spec: listLabel, placeholder, inputLabel, delay (ms), load(q) -> {groups: [{title, items: [{value, name, info}]}], empty},
  // extra {value, label, quiet} (the "+ New…" item), choose(o, typed) where o is the <li> with dataset.value. load may be async.
  function openPicker(btn, spec) {
    closeCombo(false);
    const box = document.createElement("div");
    box.className = "combo";
    const input = document.createElement("input");
    const list = document.createElement("ul");
    list.id = "combo-list";
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", spec.listLabel);
    input.type = "text";
    input.placeholder = spec.placeholder;
    input.autocomplete = "off";
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-label", spec.inputLabel);
    input.setAttribute("aria-expanded", "true");
    input.setAttribute("aria-controls", list.id);
    input.setAttribute("aria-autocomplete", "list");
    box.append(input, list);
    let opts = [], cur = -1, seq = 0, timer = 0;
    const mark = (i) => {
      cur = opts.length ? (i + opts.length) % opts.length : -1;
      opts.forEach((o, j) => o.setAttribute("aria-selected", j === cur ? "true" : "false"));
      if (cur >= 0) {
        const o = opts[cur];
        input.setAttribute("aria-activedescendant", o.id);
        if (o.offsetTop < list.scrollTop) list.scrollTop = o.offsetTop;
        else if (o.offsetTop + o.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = o.offsetTop + o.offsetHeight - list.clientHeight;
      }
      else input.removeAttribute("aria-activedescendant");
    };
    const render = (res) => {
      list.textContent = "";
      opts = [];
      cur = -1;
      input.removeAttribute("aria-activedescendant");
      for (const g of res.groups) {
        if (!g.items.length) continue;
        if (g.title) {
          const h = document.createElement("li");
          h.className = "combo-group";
          h.setAttribute("role", "presentation");
          h.textContent = g.title;
          list.append(h);
        }
        for (const it of g.items) {
          const o = document.createElement("li");
          o.id = "combo-opt-" + opts.length;
          o.setAttribute("role", "option");
          o.dataset.value = it.value;
          const name = document.createElement("span");
          name.textContent = it.name;
          o.append(name);
          if (it.info) {
            const info = document.createElement("small");
            info.textContent = it.info;
            o.append(info);
          }
          list.append(o);
          opts.push(o);
        }
      }
      if (!opts.length) {
        const e = document.createElement("li");
        e.className = "combo-empty";
        e.setAttribute("role", "presentation");
        e.textContent = res.empty;
        list.append(e);
      }
      if (spec.extra) {
        const nw = document.createElement("li");
        nw.id = "combo-opt-" + opts.length;
        nw.className = "combo-new";
        nw.setAttribute("role", "option");
        nw.dataset.value = spec.extra.value;
        nw.textContent = spec.extra.label;
        list.append(nw);
        opts.push(nw);
      }
      if (opts.length === 1 && spec.extra && spec.extra.quiet) opts[0].setAttribute("aria-selected", "false");
      else mark(0);
    };
    const draw = () => {
      const r = spec.load(input.value.trim());
      if (!r || !r.then) { render(r); return; }
      const my = ++seq;
      r.then((res) => { if (my === seq && combo && combo.box === box) render(res); });
    };
    const choose = (o) => {
      if (!o) return;
      closeCombo(true);
      spec.choose(o, input.value.trim());
    };
    input.addEventListener("input", () => {
      clearTimeout(timer);
      if (spec.delay) timer = setTimeout(draw, spec.delay); else draw();
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "ArrowDown") { e.preventDefault(); mark(cur + 1); }
      else if (e.key === "ArrowUp") { e.preventDefault(); mark(cur - 1); }
      else if (e.key === "Home" && e.altKey) { e.preventDefault(); mark(0); }
      else if (e.key === "Enter") { e.preventDefault(); choose(opts[cur]); }
      else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeCombo(true); }
      else if (e.key === "Tab") closeCombo(false);
    });
    list.addEventListener("mousedown", (e) => e.preventDefault()); // focus stays in the field
    list.addEventListener("click", (e) => choose(e.target.closest("[role=option]")));
    const outside = (e) => { if (!box.contains(e.target) && e.target !== btn) closeCombo(false); };
    document.addEventListener("mousedown", outside, true);
    combo = { box, btn, outside, sels: selectorsOf(btn) };
    btn.setAttribute("aria-expanded", "true");
    (btn.closest("dialog") || document.body).append(box); // under a modal dialog the list would be invisible
    draw();
    const r = btn.getBoundingClientRect();
    box.style.left = Math.max(8, Math.min(r.left, innerWidth - box.offsetWidth - 8)) + "px";
    const below = r.bottom + 4;
    box.style.top = (below + box.offsetHeight > innerHeight && r.top > box.offsetHeight + 8 ? r.top - box.offsetHeight - 4 : below) + "px";
    input.focus({ preventScroll: true });
  }

  async function openCombo(btn) {
    closeCombo(false);
    const mode = btn.dataset.sprintPick;
    const bulk = mode === "bulk";
    // the value is a sprint number, plan.js takes the choice
    const plan = mode === "plan" || mode === "plan-bulk";
    const pick = bulk || plan ? null : btn.closest("[data-pick-of]");
    let list0;
    try {
      list0 = await apiAll("/api/v1/sprints");
    } catch (e) { say(e.message, true); return; }
    const seen = new Map();
    for (const s of list0) {
      if (s.state === "closed" || (!bulk && !plan && String(s.id) === pick.dataset.pickSprint)) continue;
      seen.set(bulk ? s.name : String(s.id), { ...s });
    }
    const all = [...seen.values()].sort((a, b) => (a.state === "active" ? 0 : 1) - (b.state === "active" ? 0 : 1) ||
      (a.start_date ? 0 : 1) - (b.start_date ? 0 : 1) || String(a.start_date || "").localeCompare(String(b.start_date || "")) || a.id - b.id);
    openPicker(btn, {
      listLabel: T("js.app.sprints"),
      placeholder: T("js.app.search_sprints"),
      inputLabel: bulk || mode === "plan-bulk" ? T("js.app.combo_bulk") : plan ? T("js.app.combo_one") : T("js.app.combo_handle", pick.dataset.pickHandle),
      extra: { value: NEW_SPRINT, label: T("js.app.new_sprint_opt") },
      load(q) {
        q = q.toLowerCase();
        const groups = [["active", T("js.app.g_active")], ["planned", T("js.app.g_planned")]].map(([state, title]) => ({
          title,
          items: all.filter((s) => s.state === state && (!q || s.name.toLowerCase().includes(q))).map((s) => {
            const dates = s.start_date || s.end_date ? ymd(s.start_date) + "–" + ymd(s.end_date) + " · " : "";
            return { value: bulk ? s.name : String(s.id), name: s.name, info: dates + s.points + (s.capacity != null ? " / " + s.capacity : "") + " SP" };
          }),
        }));
        // "Next" stays last, so Enter takes the active sprint
        const label = T("js.app.next_sprint"), planned = all.find((s) => s.state === "planned" && !s.demo);
        if ((bulk || plan || pick.dataset.pickSprint !== "next") && label.toLowerCase().includes(q)) {
          groups.push({ title: "", items: [{ value: "next", name: label, info: planned ? planned.name : T("js.app.next_wait") }] });
        }
        return { groups, empty: all.length ? T("js.app.no_match") : T("js.app.no_open_sprints") };
      },
      async choose(o) {
        let v = o.dataset.value;
        if (v === NEW_SPRINT) {
          const sp = await newSprint();
          if (!sp) return;
          v = bulk ? sp.name : String(sp.id);
        }
        // on planning the server resolves "next" in the batch edit
        if (plan && v === "next") markNext(btn.dataset.planOf ? [Number(btn.dataset.planOf)] : pickedIDs());
        else if (plan) { if (window.TB.onPlanPick) window.TB.onPlanPick(btn, v); }
        else if (bulk) bulkSprint(v, btn);
        else moveSprint(pick, v, btn.isConnected ? btn : null);
      },
    });
  }

  // The page's link form names the type from the open issue's side, the dialog from the new one's: hence the reverse.
  const NEW_ISSUE = "__new";
  const REVERSE = { blocks: "blocked_by", blocked_by: "blocks", relates_to: "relates_to", subtask_of: "parent_of", parent_of: "subtask_of", duplicates: "duplicated_by", duplicated_by: "duplicates" };
  function newLinked(form, btn, typed) {
    const key = form.dataset.linkNew;
    newIssue({ dataset: { linkTo: key, linkType: REVERSE[form.elements.type.value], linkLabel: key + " " + form.dataset.linkTitle, summary: typed } }, btn);
  }

  function openLinkPick(btn) {
    const form = btn.closest("form");
    openPicker(btn, {
      listLabel: T("js.app.link_issues"),
      placeholder: T("js.app.link_search"),
      inputLabel: T("js.app.link_issues"),
      extra: form.dataset.linkNew ? { value: NEW_ISSUE, label: T("js.app.link_new"), quiet: true } : null,
      delay: 200,
      async load(q) {
        const q1 = q.replace(/^#/, "");
        if (!q1) return { groups: [], empty: T("js.app.link_type") };
        try {
          const r = await api("GET", "/api/v1/issues?limit=8&q=" + encodeURIComponent(q1));
          return { groups: [{ title: "", items: (r.items || []).map((t) => ({ value: t.key || String(t.id), name: (t.key || "#" + t.id) + " " + t.title })) }], empty: T("js.app.link_none") };
        } catch (x) { return { groups: [], empty: x.message }; }
      },
      choose(o, typed) {
        if (o.dataset.value === NEW_ISSUE) { newLinked(form, btn, typed); return; }
        form.elements.to.value = o.dataset.value;
        btn.textContent = o.firstChild.textContent;
        form.querySelector("button:not([type=button])").focus();
      },
    });
  }
  window.addEventListener("scroll", () => { if (combo) closeCombo(false); }, { passive: true });

  main.addEventListener("click", (e) => {
    const open = e.target.closest("button[data-sprint-pick]");
    if (open) {
      e.preventDefault();
      if (combo && combo.btn === open) closeCombo(true);
      else openCombo(open);
      return;
    }
    const lp = e.target.closest("button[data-link-pick]");
    if (lp) {
      e.preventDefault();
      if (combo && combo.btn === lp) closeCombo(true);
      else openLinkPick(lp);
      return;
    }
    const q = e.target.closest("button[data-sprint-quick]");
    if (q) { e.preventDefault(); moveSprint(q.closest("[data-pick-of]"), q.dataset.sprintId, q); return; }
    const rm = e.target.closest("button[data-sprint-remove]");
    if (rm) { e.preventDefault(); moveSprint(rm.closest("[data-pick-of]"), "", rm); return; }
    const um = e.target.closest("button[data-next-remove]");
    if (um) {
      e.preventDefault();
      const row = um.closest("li[data-at]");
      if (row && window.TBMove) TBMove.move([TBMove.item(row)], "backlog");
      else run(api("PATCH", "/api/v1/issues/" + um.dataset.nextRemove, { sprint: "" }), T("js.app.unmarked", um.dataset.handle));
      return;
    }
    const brm = e.target.closest("button[data-bulk-sprint-remove]");
    if (brm) { e.preventDefault(); if (brm.getAttribute("aria-disabled") === "true") say(brm.title, true); else if (window.TBMove) {
      const items = [...main.querySelectorAll("input.pick:checked")].map((c) => c.closest("[data-at]")).filter(Boolean).map(TBMove.item);
      TBMove.move(items, "backlog").then((done) => { if (done) main.querySelectorAll("input.pick:checked").forEach((c) => { c.checked = false; c.dispatchEvent(new Event("change", { bubbles: true })); }); });
    } else bulkSprint("backlog", brm); }
  });
  document.addEventListener("tb:sprint", (e) => {
    const row = e.detail.row;
    if (row && row.matches(".yt-ihead") && window.TBIssue) {
      if (!TBIssue.sprintKey(e.detail.choose)) say(e.detail.choose ? T("js.app.no_sprint_choose") : T("js.app.no_sprint_quick"), true);
      return;
    }
    const b = row && row.querySelector(e.detail.choose ? "button[data-sprint-pick]" : "button[data-sprint-quick]");
    if (b) { remember(b); b.click(); }
    else say(e.detail.choose ? T("js.app.no_sprint_choose") : T("js.app.no_sprint_quick"), true);
  });

  // a new issue must not seem to vanish from the list in view
  function announceCreated(t) {
    const title = t.title.length > 60 ? t.title.slice(0, 59) + "…" : t.title;
    toast.textContent = T("js.app.created");
    const a = document.createElement("a");
    a.href = "/browse/" + (t.key || t.id);
    a.textContent = (t.key || "#" + t.id) + " " + title;
    toast.append(a, t.sprint ? T("js.app.in_sprint", t.sprint) : t.next_sprint ? T("js.app.in_sprint", T("js.app.next_sprint"))
      : t.category === "backlog" ? T("js.app.in_backlog_suffix") : " · " + t.status_label);
    const notes = t.notes || [];
    if (notes.length) toast.append(". " + notes.join(" "));
    toast.className = "show has-link" + (notes.length ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, notes.length ? 15000 : 8000);
    const row = main.querySelector('[data-id="' + t.id + '"]');
    if (row) {
      row.classList.add("just-created");
      row.scrollIntoView({ block: "nearest" });
      setTimeout(() => row.classList.remove("just-created"), 4000);
    }
  }

  main.addEventListener("submit", (e) => {
    const form = e.target.closest("form[data-form]");
    if (!form) return;
    e.preventDefault();
    const data = formJSON(form);
    const id = taskID();
    switch (form.dataset.form) {
      case "edit": {
        // the form's updated_at keeps what an agent wrote meanwhile
        const changed = changedFields(form);
        if (!Object.keys(changed).length) { say(T("js.app.nothing_to_save")); break; }
        changed.if_updated_at = form.dataset.updated;
        if ("tags" in changed) changed.tags = changed.tags ? [changed.tags] : [];
        if (changed.status === "") delete changed.status;
        run(withLabels((b) => ack((x) => api("PATCH", "/api/v1/issues/" + id, { ...b, ...x })), changed), T("js.app.saved"));
        break;
      }
      case "comment":
        run(api("POST", "/api/v1/issues/" + id + "/comments", data), T("js.app.comment_added"));
        break;
      case "comment-edit":
        run(keepTyped((f) => api("PATCH", "/api/v1/comments/" + f.dataset.entry,
          { text: f.elements.text.value.trim(), if_seen: { text: seenValue(f.elements.text) } }), form), T("js.app.comment_edited"));
        break;
      case "worklog":
        if (data.remaining_hours === "") delete data.remaining_hours;
        else data.remaining_hours = Number(String(data.remaining_hours).replace(",", "."));
        run(api("POST", "/api/v1/issues/" + id + "/worklog", data).then((w) => { form.reset(); return w; }), T("js.app.time_logged"));
        break;
      case "link":
        data.to = String(data.to).replace("#", "").trim();
        if (!data.to) { say(T("js.app.link_pick_first"), true); break; }
        run(api("POST", "/api/v1/issues/" + id + "/links", data), T("js.app.link_added"));
        break;
    }
  });

  main.addEventListener("toggle", (e) => {
    const d = e.target;
    if (d.matches && d.matches("details.yt-add") && d.open) { const b = d.querySelector("[data-link-pick]"); if (b) openLinkPick(b); }
  }, true);

  // the diff of a text is computed when asked for; toggle does not bubble
  document.addEventListener("toggle", async (e) => {
    const d = e.target;
    if (!d.matches || !d.matches("details[data-diff]") || !d.open) return;
    const body = d.querySelector("[data-diff-body]");
    if (body.firstChild) return;
    body.textContent = "…";
    let r;
    try { r = await TBErr.fetch(d.dataset.diff); } catch (err) { body.textContent = ""; return; }
    if (r.redirected && new URL(r.url).pathname === "/login") { TBErr.signedOut(); return; }
    if (r.ok) body.innerHTML = await r.text();
    else { body.textContent = ""; TBErr.banner("stale", TBErr.text(r)); }
  }, true);

  // bfcache restores the last choice in the filters while the list follows the address
  window.addEventListener("pageshow", (e) => {
    if (e.persisted) document.querySelectorAll("form[data-autosubmit][autocomplete=off]").forEach((f) => f.reset());
  });

  main.addEventListener("change", (e) => {
    const f = e.target.closest("form[data-autosubmit]") || (e.target.form && e.target.form.matches("form[data-autosubmit]") ? e.target.form : null);
    if (f) { f.requestSubmit ? f.requestSubmit() : f.submit(); return; }
    const pr = e.target.closest("select[data-priority-of]");
    if (pr) {
      run(api("PATCH", "/api/v1/issues/" + pr.dataset.priorityOf, { priority: pr.value }), T("js.app.priority_set", pr.value));
      return;
    }
    const sel = e.target.closest("select[data-status-of]");
    if (sel) {
      run(ack((x) => api("PATCH", "/api/v1/issues/" + sel.dataset.statusOf, { status: sel.value, ...x })), T("js.app.status_changed"));
      return;
    }
    if (e.target.matches("input.pick")) updateBulk();
    if (e.target.matches("form[data-form=edit] [name=project]")) projectChanged(e.target);
  });

  async function projectChanged(sel) {
    const form = sel.form;
    const box = form.querySelector("[data-status-map]");
    const pick = box.querySelector("select");
    const cur = form.dataset.status, cat = form.dataset.category;
    let wf;
    try { wf = await api("GET", "/api/v1/projects/" + encodeURIComponent(sel.value || "-") + "/workflow"); }
    catch (e) { say(e.message, true); return; }
    pick.innerHTML = "";
    box.hidden = true;
    if (wf.statuses.some((s) => s.key === cur) || sel.value === sel.querySelector("option[selected]")?.value) return;
    const def = wf.statuses.find((s) => s.category === cat) || wf.statuses.find((s) => s.category === "backlog");
    for (const s of wf.statuses) {
      const o = new Option(s.label, s.key, false, def && s.key === def.key);
      pick.add(o);
    }
    box.querySelector("[data-wf-name]").textContent = wf.name;
    box.hidden = false;
  }

  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    if (b.dataset.setStatus) {
      const st = b.dataset.setStatus;
      const body = { status: st };
      const cat = b.dataset.category;
      if (cat === "waiting" || cat === "cancelled") {
        const why = await askText(cat === "waiting" ? T("js.app.why_waiting", b.textContent.trim()) : T("js.app.why_cancelled"));
        if (why === null) return;
        if (why.trim()) body.comment = why.trim();
      }
      run(ack((x) => api("PATCH", "/api/v1/issues/" + taskID(), { ...body, ...x })), T("js.app.status_changed"));
    } else if (b.dataset.unlink) {
      const q = new URLSearchParams({ type: b.dataset.unlink, to: b.dataset.to });
      run(api("DELETE", "/api/v1/issues/" + taskID() + "/links?" + q), T("js.app.link_removed"));
    } else if (b.dataset.move) {
      const row = b.closest("li.row");
      const sib = b.dataset.move === "up" ? prevRow(row) : nextRow(row);
      if (!sib) return;
      const body = {};
      body[b.dataset.move === "up" ? "before" : "after"] = Number(sib.dataset.id);
      run(api("POST", "/api/v1/issues/" + row.dataset.id + "/move", body));
    } else if (b.dataset.bulkStatus || b.hasAttribute("data-bulk-apply")) {
      const v = b.dataset.bulkStatus || main.querySelector("[data-bulk-select]").value;
      const ids = [...main.querySelectorAll("input.pick:checked")].map((c) => Number(c.value));
      if (!ids.length) return;
      const [kind, key] = v.split(":");
      const body = { ids };
      body[kind === "category" ? "category" : "status"] = key;
      run(ack((x) => api("POST", "/api/v1/issues/bulk", { ...body, ...x })).catch((e) => {
        const f = e.data && e.data.failures;
        if (f && f.length) e.message = T("js.app.nothing_changed") + f.map((x) => "#" + x.id + ": " + x.error).join("; ");
        throw e;
      }), T("js.app.changed", ids.length));
    }
  });

  // a drop never sets an own field, so it lights up the whole column and not one lane of the field
  const markDrop = (col) => {
    const lit = col.closest("[data-lanes-field]") ? [...main.querySelectorAll('.col[data-col="' + CSS.escape(col.dataset.col) + '"]')] : [col];
    main.querySelectorAll(".drop-col").forEach((x) => lit.includes(x) || x.classList.remove("drop-col"));
    lit.forEach((x) => x.classList.add("drop-col"));
  };
  window.TB = { markDrop, undoMove, yes, askText, openDialog, formDialog, keyedDialog, slug, newProject, newRelease, newSprint, moveSprint, sprintMoved, creators, isTop, api, apiAll, run, refresh, keepTyped, seenValue, resetEdit, say, sayUndo, withLabels, ack, me: ME, hooks };

  function prevRow(r) { let p = r.previousElementSibling; while (p && !p.matches("li.row")) p = p.previousElementSibling; return p; }
  function nextRow(r) { let n = r.nextElementSibling; while (n && !n.matches("li.row")) n = n.nextElementSibling; return n; }

  function updateBulk() {
    const bar = main.querySelector("[data-bulk]");
    if (!bar) return;
    const n = main.querySelectorAll("input.pick:checked").length;
    bar.hidden = n === 0;
    let pts = 0;
    for (const c of main.querySelectorAll("input.pick:checked")) pts += Number((c.closest("[data-points]") || { dataset: {} }).dataset.points) || 0;
    bar.querySelector("[data-bulk-count]").textContent = T("js.app.selected", n) + (pts ? " · " + pts + " SP" : "");
    const sp = bar.querySelector("[data-sprint-pick=bulk]");
    if (sp) sp.textContent = main.querySelector("[data-groups=sprints]") ? T("js.app.other_sprint") : T("js.app.add_n_sprint", n);
  }

  main.addEventListener("dragstart", (e) => {
    const el = e.target.closest(".card[draggable=true][data-id]");
    if (!el) return;
    dragging = el;
    const box = el.querySelector("input.pick");
    group = box && box.checked ? [...main.querySelectorAll(".board .card")].filter((c) => c.querySelector("input.pick:checked")) : [el];
    group.forEach((c) => c.classList.add("dragging"));
    main.querySelectorAll("[data-drop-status], [data-drop-cat]").forEach((c) => {
      if (takes(c)) c.classList.add("can-drop");
    });
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", el.dataset.id);
  });
  main.addEventListener("dragend", () => {
    group.forEach((c) => c.classList.remove("dragging"));
    group = [];
    dragging = null;
    main.querySelectorAll(".drop-col, .can-drop").forEach((x) => x.classList.remove("drop-col", "can-drop"));
  });

  // a card from several lanes does not move to another lane; a single card keeps its usual rule
  function takes(col) {
    if (group.length < 2) return !!dropTarget(dragging, col);
    const lanes = new Set(group.map((c) => (c.closest(".col[data-lane]") || { dataset: {} }).dataset.lane));
    if (col.closest("[data-lanes=assignee]") && lanes.size > 1 && [...lanes].some((l) => l !== col.dataset.lane)) return false;
    return group.some((c) => dropTarget(c, col));
  }
  // the server checks it anyway
  function dropTarget(card, col) {
    if (foreignLane(card, col)) return null;
    const allowed = (card.dataset.allowed || "").split(" ").filter(Boolean);
    if (col.dataset.dropStatus) return allowed.includes(col.dataset.dropStatus) ? col.dataset.dropStatus : null;
    const cur = card.closest("[data-drop-cat]");
    if (cur && cur.dataset.dropCat === col.dataset.dropCat) return null;
    for (const pair of (card.dataset.catTargets || "").split(" ")) {
      const [cat, st] = pair.split("=");
      if (cat === col.dataset.dropCat) return st;
    }
    return null;
  }
  // another assignee's lane needs assign; take reaches only one's own lane with a free issue
  function foreignLane(card, col) {
    const from = card.closest(".col[data-lane]");
    if (!col.closest("[data-lanes=assignee]") || !from || from.dataset.lane === col.dataset.lane) return false;
    if (card.hasAttribute("data-assign")) return false;
    return !(card.hasAttribute("data-take") && col.dataset.lane === "a:" + document.body.dataset.me);
  }
  main.addEventListener("dragover", (e) => {
    if (!dragging) return;
    const col = e.target.closest("[data-drop-status], [data-drop-cat]");
    if (col && takes(col)) {
      e.preventDefault();
      TB.markDrop(col);
    }
  });
  main.addEventListener("drop", (e) => {
    if (!dragging) return;
    e.preventDefault();
    const id = dragging.dataset.id;
    const col = e.target.closest("[data-drop-status], [data-drop-cat]");
    if (group.length > 1) {
      if (!col || !takes(col)) return;
      const ids = group.map((c) => Number(c.dataset.id)), known = {};
      group.forEach((c) => { known[c.dataset.id] = c.dataset.updated; });
      const to = col.dataset.dropStatus ? { status: col.dataset.dropStatus } : { category: col.dataset.dropCat };
      run(ack((x) => api("POST", "/api/v1/issues/bulk", { ids, ...to, if_updated_at: known, ...x })).catch(bulkFail), T("js.app.status_changed"));
      return;
    }
    const st = col && dropTarget(dragging, col);
    if (st) run(ack((x) => api("PATCH", "/api/v1/issues/" + id, { status: st, ...x })), T("js.app.status_changed"));
  });
})();
