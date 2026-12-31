// перечитывается страница только после переезда карточек, архива, удаления и структурных правок меток
(function () {
  "use strict";
  const T = window.t, Tn = window.tn;
  const { yes, askText, openDialog } = window.TB;
  const root = document.querySelector("[data-settings]");
  if (!root) return;
  const PROJECT = root.dataset.project || "";
  const toast = document.getElementById("toast");
  let CATS = []; // [ключ, подпись] из /api/v1/meta: порядок, подписи и цвета на сервере

  function say(msg, bad) {
    toast.textContent = msg;
    toast.className = "show" + (bad ? " bad" : "");
    clearTimeout(say.t);
    say.t = setTimeout(() => { toast.className = ""; }, bad ? 8000 : 2500);
  }

  async function api(method, url, body) {
    const opt = { method, headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    const r = await TBErr.fetch(url, opt);
    if (r.status === 401) throw TBErr.signedOut();
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(TBErr.text(r, data));
      err.status = r.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  const done = (msg) => () => { say(msg); setTimeout(() => location.reload(), 600); };
  const fail = (e) => say(e.message, true);
  const failIn = (sec) => (e) => { if (sec) paint(sec, "failed"); fail(e); };
  const el = (tag, attrs, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (k === "text") n.textContent = v;
      else if (v !== false && v != null) n.setAttribute(k, v === true ? "" : v);
    }
    kids.forEach((k) => n.append(k));
    return n;
  };
  const changed = (inp) => inp.value !== inp.dataset.orig;

  const valOf = (i) => (i.type === "checkbox" ? String(i.checked) : i.value);
  const tracked = (sec) => [...sec.querySelectorAll("[data-track]")];
  const snapshot = (sec) => { tracked(sec).forEach((i) => { i.dataset.orig = valOf(i); }); delete sec.dataset.touched; };
  function paint(sec, kind) {
    const st = sec.querySelector("[data-state]");
    if (!st) return;
    st.className = "ps-state" + (kind === "none" ? "" : " " + kind);
    st.textContent = kind === "dirty" ? T("js.settings.st_dirty")
      : kind === "saved" ? T("js.settings.st_saved", new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }))
      : kind === "failed" ? T("js.settings.st_failed")
      : T("js.settings.st_none");
    const b = sec.querySelector("[data-save]");
    if (b) b.disabled = kind !== "dirty" && kind !== "failed";
  }
  const isDirty = (sec) => !!sec.dataset.touched || tracked(sec).some((i) => valOf(i) !== i.dataset.orig);
  function refresh(sec) {
    if (!sec) return;
    const st = sec.querySelector("[data-state]");
    if (isDirty(sec)) paint(sec, "dirty");
    else if (st && (st.classList.contains("dirty") || st.classList.contains("failed"))) paint(sec, "none");
  }
  const touch = (sec) => { if (sec) { sec.dataset.touched = "1"; refresh(sec); } };
  const saved = (sec) => { snapshot(sec); paint(sec, "saved"); };
  root.querySelectorAll("[data-sec]").forEach(snapshot);
  const onEdit = (e) => { const sec = e.target.closest("[data-sec]"); if (sec && e.target.matches("[data-track]")) refresh(sec); };
  root.addEventListener("input", onEdit);
  root.addEventListener("change", onEdit);
  root.addEventListener("keydown", (e) => {
    if (!((e.ctrlKey || e.metaKey) && !e.altKey && e.code === "KeyS")) return;
    const sec = e.target.closest("[data-sec]");
    // строка с фокусом, иначе все изменённые
    if (sec && sec.dataset.sec === "labels") {
      const rows = [...sec.querySelectorAll("tr[data-label]")].filter((r) => [...r.querySelectorAll("[data-track]")].some((i) => valOf(i) !== i.dataset.orig));
      const cur = e.target.closest("tr[data-label]");
      const todo = cur ? rows.filter((r) => r === cur) : rows;
      if (!todo.length) return;
      e.preventDefault();
      todo.forEach((r) => r.querySelector("[data-act=save-label]").click());
      return;
    }
    const b = sec && sec.querySelector("[data-save]");
    if (!b || b.disabled) return;
    e.preventDefault();
    b.click();
  });
  window.addEventListener("beforeunload", (e) => {
    if (root.querySelector(".ps-state.dirty, .ps-state.failed")) { e.preventDefault(); e.returnValue = ""; }
  });

  function renderPlan(box, plan, onApply, applyText) {
    box.innerHTML = "";
    if (plan.changes && plan.changes.length) {
      box.append(el("ul", {}, ...plan.changes.map((c) => el("li", { text: c }))));
    }
    const moves = (plan.moves || []).filter((m) => m.count > 0);
    if (moves.length) {
      const t = el("table", { class: "set-table" }, el("thead", {}, el("tr", {},
        el("th", { text: T("js.settings.th_status") }), el("th", { text: T("js.settings.th_cards") }), el("th", { text: T("js.settings.th_to") }))));
      const tb = el("tbody");
      for (const m of moves) {
        const sel = el("select", { "data-from": m.from });
        for (const o of m.options) sel.add(new Option(o.label + " (" + o.key + ")", o.key, false, o.key === m.to));
        tb.append(el("tr", {}, el("td", { text: m.from_label }), el("td", { text: String(m.count) }), el("td", {}, sel)));
      }
      t.append(tb);
      box.append(el("p", { class: "small", text: T("js.settings.plan_intro") }), t);
    } else {
      box.append(el("p", { class: "small muted", text: T("js.settings.no_moves") }));
    }
    const btn = el("button", { type: "button", class: "primary", text: applyText });
    btn.addEventListener("click", () => {
      const mapping = {};
      box.querySelectorAll("select[data-from]").forEach((s) => { mapping[s.dataset.from] = s.value; });
      onApply(mapping);
    });
    box.append(btn);
  }

  const gitSec = root.querySelector("[data-git]");
  if (gitSec) {
    const url = "/api/v1/projects/" + encodeURIComponent(gitSec.dataset.git) + "/git/repos";
    gitSec.addEventListener("click", async (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      try {
        if (b.hasAttribute("data-git-token")) {
          const r = await api("POST", url, {});
          const box = gitSec.querySelector("[data-git-reveal]");
          box.querySelector("code").textContent = r.token;
          box.hidden = false;
          b.hidden = true;
        } else if (b.hasAttribute("data-git-copy")) {
          await navigator.clipboard.writeText(b.parentElement.querySelector("code").textContent);
          say(T("js.settings.git_copied"));
        } else if (b.hasAttribute("data-git-read")) {
          await api("PUT", url + "/" + b.closest("[data-git-repo]").dataset.gitRepo + "/remote", {});
          done(T("js.settings.git_added"))();
        } else if (b.hasAttribute("data-git-remove")) {
          const row = b.closest("[data-git-repo]");
          if (!await yes(T("js.settings.git_remove", row.dataset.name || "—"))) return;
          await api("DELETE", url + "/" + row.dataset.gitRepo);
          done(T("js.settings.git_removed"))();
        }
      } catch (err) { fail(err); }
    });
    const add = gitSec.querySelector("[data-git-add]");
    if (add) add.addEventListener("submit", async (e) => {
      e.preventDefault();
      const repo = add.querySelector("[name=repo]"), token = add.querySelector("[name=token]"), bad = add.querySelector(".git-err");
      const button = add.querySelector("[type=submit]");
      bad.hidden = true;
      repo.removeAttribute("aria-invalid");
      button.disabled = true;
      try {
        await api("POST", url, { repo: repo.value, server: add.dataset.server, token: token ? token.value : "" });
        done(T("js.settings.git_added"))();
      } catch (err) {
        button.disabled = false;
        bad.textContent = err.message;
        bad.hidden = false;
        repo.setAttribute("aria-invalid", "true");
      }
    });
  }

  root.querySelectorAll("[data-git-server]").forEach((sec) => {
    const url = "/api/v1/git/servers/" + encodeURIComponent(sec.dataset.gitServer);
    const form = sec.querySelector("[data-git-save]");
    if (form) form.addEventListener("submit", async (e) => {
      e.preventDefault();
      try {
        await api("PUT", url + "/token", { token: form.querySelector("input").value });
        done(T("js.settings.git_token_saved"))();
      } catch (err) { fail(err); }
    });
    sec.addEventListener("click", async (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      try {
        if (b.hasAttribute("data-git-replace")) {
          form.hidden = false;
          form.querySelector("input").focus();
        } else if (b.hasAttribute("data-git-check")) {
          b.disabled = true;
          await api("POST", url + "/check", {});
          done(T("js.settings.git_checked"))();
        } else if (b.hasAttribute("data-git-drop")) {
          if (!await yes(T("js.settings.git_drop", sec.dataset.name))) return;
          await api("DELETE", url + "/token");
          done(T("js.settings.git_token_removed"))();
        }
      } catch (err) { b.disabled = false; fail(err); }
    });
  });

  root.querySelectorAll("[data-mode-set]").forEach((b) => b.addEventListener("click", async () => {
    const mode = b.dataset.modeSet;
    if (mode === b.parentElement.dataset.mode) return;
    const url = "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/mode";
    const dlg = document.getElementById("dlg-mode");
    try {
      const plan = await api("PUT", url, { mode, dry_run: true });
      dlg.querySelectorAll("[data-mode-to]").forEach((e) => { e.hidden = e.dataset.modeTo !== mode; });
      dlg.querySelectorAll("[data-count]").forEach((e) => { e.textContent = plan.counts[e.dataset.count]; });
      const moves = dlg.querySelector("[data-mode-moves]");
      moves.hidden = !plan.moves.length;
      moves.querySelector("ul").replaceChildren(...plan.moves.map((m) => {
        const li = document.createElement("li");
        li.textContent = m.from_label + " → " + m.to_label + ": " + m.count;
        return li;
      }));
      dlg.querySelector("[data-mode-checklist]").hidden = !plan.checklist;
      dlg.querySelector("[data-mode-restricted]").hidden = !plan.needs_admin;
      dlg.querySelector("button.primary").disabled = !!plan.needs_admin;
      if (await window.TB.formDialog(dlg, { focus: "button.primary", submit: () => api("PUT", url, { mode }) })) location.reload();
    } catch (err) { fail(err); }
  }));

  const wfNew = root.querySelector("[data-wf-new]");
  if (wfNew) {
    const box = root.querySelector("[data-wf-change] [data-plan]");
    const url = "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/workflow";
    wfNew.addEventListener("change", () => {
      const wid = Number(wfNew.value);
      box.innerHTML = "";
      if (wid === Number(root.dataset.workflow)) return;
      api("POST", url, { workflow_id: wid, dry_run: true })
        .then((plan) => renderPlan(box, plan, (mapping) => {
          api("POST", url, { workflow_id: wid, mapping })
            .then((p) => done(T("js.settings.wf_changed", p.moved))()).catch(fail);
        }, T("js.settings.change_wf"))).catch(fail);
    });
  }

  async function projectAction(act) {
    const key = PROJECT;
    const url = "/api/v1/projects/" + encodeURIComponent(key);
    const sec = root.querySelector("#general");
    if (act === "save-project") {
      const body = {};
      const name = sec.querySelector("[name=name]"), color = sec.querySelector("[name=color]"), prefix = sec.querySelector("[name=prefix]");
      if (changed(name)) body.name = name.value.trim();
      if (changed(color)) body.color = color.value;
      if (changed(prefix)) {
        body.prefix = prefix.value.trim().toUpperCase();
        if (!await yes(T("js.settings.prefix_confirm", body.prefix))) return;
      }
      if (!("name" in body) && !("color" in body) && !("prefix" in body)) return say(T("js.settings.nothing_to_save"));
      return api("PATCH", url, body).then((p) => {
        say(T("js.settings.project_saved"));
        if (p && p.prefix) prefix.value = p.prefix;
        saved(sec);
        const opt = root.querySelector("[data-project-pick] option:checked");
        if (opt) opt.textContent = opt.textContent.replace(/^.*(?= \()/, name.value.trim());
        root.querySelector(".ps-dot").style.setProperty("--c", color.value);
      });
    }
    if (act === "archive") {
      try {
        return await api("POST", url + "/archive", {}).then(done(T("js.settings.project_archived")));
      } catch (e) {
        if (!(e.data && e.data.confirm_required)) throw e;
        const list = (e.data.tasks || []).map((t) => "#" + t.id + " " + t.title + " — " + (t.status_label || t.status)).join("\n");
        if (!await yes(T("js.settings.archive_confirm", e.data.count, list))) return;
        return api("POST", url + "/archive", { confirm: true }).then(done(T("js.settings.project_archived")));
      }
    }
    if (act === "unarchive") return api("POST", url + "/unarchive", {}).then(done(T("js.settings.project_restored")));
    if (act === "delete-project") {
      const total = Number(root.dataset.total);
      let q = "";
      if (total > 0) {
        const typed = await askText(Tn("js.settings.delete_prompt", total));
        if (typed === null) return;
        q = "?delete_tasks=" + encodeURIComponent(typed.trim());
      } else if (!await yes(T("js.settings.delete_empty", key))) return;
      return api("DELETE", url + q).then(() => { say(T("js.settings.project_deleted")); setTimeout(() => { location.href = "/settings"; }, 600); });
    }
  }

  async function labelAction(act, tr) {
    const key = tr.dataset.label;
    const url = "/api/v1/labels/" + encodeURIComponent(key);
    if (act === "save-label") {
      const body = {};
      for (const f of ["name", "color", "description"]) {
        const inp = tr.querySelector("[name=" + f + "]");
        if (changed(inp)) body[f] = inp.value.trim();
      }
      if (Object.keys(body).length === 0) return say(T("js.settings.nothing_to_save"));
      return api("PATCH", url, body).then(() => {
        say(T("js.settings.label_saved"));
        tr.querySelectorAll("[data-track]").forEach((i) => { i.dataset.orig = valOf(i); });
        const tag = tr.querySelector(".tag");
        if (tag) tag.style.setProperty("--c", tr.querySelector("[name=color]").value);
        const sec = tr.closest("[data-sec]");
        paint(sec, isDirty(sec) ? "dirty" : "saved");
      });
    }
    if (act === "merge-label") {
      const into = tr.querySelector("[name=into]").value;
      if (!into) return say(T("js.settings.pick_merge"), true);
      if (!await yes(T("js.settings.merge_confirm", key, into, tr.dataset.usage, key, into, key))) return;
      return api("POST", url + "/merge", { into }).then((l) => done(l.skipped_archived
        ? T("js.settings.merged_archived", l.skipped_archived, key) : T("js.settings.merged"))());
    }
    if (act === "delete-label") {
      const n = Number(tr.dataset.usage);
      if (!await yes(n ? T("js.settings.label_delete_used", key, n) : T("js.settings.label_delete", key))) return;
      return api("DELETE", url + "?confirm=" + n).then((r) => done(r.skipped_archived
        ? T("js.settings.label_removed_archived", r.skipped_archived) : T("js.settings.label_deleted"))());
    }
  }

  async function demoAction(b) {
    const add = b.dataset.act === "demo-add";
    if (!await yes(T(add ? "js.settings.demo_add_confirm" : "js.settings.demo_remove_confirm"))) return;
    b.disabled = true;
    const ok = done(T(add ? "js.settings.demo_added" : "js.settings.demo_removed"));
    try {
      return await api(add ? "POST" : "DELETE", "/api/v1/demo").then(ok);
    } catch (e) {
      if (!(e.data && e.data.confirm_required)) { b.disabled = false; throw e; }
      const list = (e.data.tasks || []).map((t) => "#" + t.id + " " + t.title).join("\n");
      if (!await yes(T("js.settings.demo_foreign_confirm", e.data.count, list))) { b.disabled = false; return; }
      return api("DELETE", "/api/v1/demo?confirm=" + e.data.count).then(ok);
    }
  }

  const usage = root.querySelector("[data-usage-switch]");
  if (usage) usage.addEventListener("change", () => {
    const on = usage.checked;
    usage.disabled = true;
    api("PUT", "/api/v1/usage/settings", { enabled: on }).then(() => {
      document.body.toggleAttribute("data-usage", on);
      say(T(on ? "js.settings.usage_on" : "js.settings.usage_off"));
    }).catch((e) => { usage.checked = !on; fail(e); }).finally(() => { usage.disabled = false; });
  });

  const ed = root.querySelector(".wf-editor");
  const wfSec = root.querySelector("[data-sec=workflows]");
  let wf = null; // { statuses: [...], transitions: Set("from>to") }
  let counts = {};
  let seen = null; // изменённый с тех пор сервер не запишет

  function drawStatuses() {
    const tb = ed.querySelector("[data-statuses]");
    tb.innerHTML = "";
    wf.statuses.forEach((s, i) => {
      const cat = el("select", { "data-f": "category", "aria-label": T("js.settings.category") });
      CATS.forEach(([k, l]) => cat.add(new Option(l, k, false, k === s.category)));
      const n = counts[s.was || s.key] || 0;
      tb.append(el("tr", { "data-i": i },
        el("td", {}, el("button", { type: "button", "data-mv": "-1", "aria-label": T("js.settings.up"), text: "↑" }),
          el("button", { type: "button", "data-mv": "1", "aria-label": T("js.settings.down"), text: "↓" })),
        el("td", {}, el("input", { "data-f": "key", value: s.key, size: 14, placeholder: T("js.settings.key_ph"), "aria-label": T("js.settings.key") })),
        el("td", {}, el("input", { "data-f": "label", value: s.label, maxlength: 40, "aria-label": T("js.settings.label") })),
        el("td", {}, el("input", { type: "color", "data-f": "color", value: s.color || "#868e96", "aria-label": T("js.settings.color") })),
        el("td", {}, cat),
        el("td", {}, el("input", { type: "checkbox", "data-f": "waits_owner", checked: !!s.waits_owner, disabled: s.category !== "waiting",
          "aria-label": T("js.settings.waits_owner"), title: T("js.settings.waits_owner_hint") }),
          el("input", { type: "checkbox", "data-f": "queue", checked: !!s.queue, disabled: s.category !== "active",
          "aria-label": T("js.settings.queue"), title: T("js.settings.queue_hint") })),
        el("td", {}, el("input", { "data-f": "wip", value: s.wip == null ? "" : s.wip, size: 3, inputmode: "numeric", placeholder: "—", "aria-label": T("js.settings.wip") })),
        el("td", { text: String(n) }),
        el("td", {}, el("button", { type: "button", "data-del": i, class: "danger", text: "×", title: n ? T("js.settings.del_has_cards") : T("js.settings.del_status") }))));
    });
    drawMatrix();
  }

  function drawMatrix() {
    const box = ed.querySelector("[data-matrix]");
    box.innerHTML = "";
    const t = el("table", { class: "matrix" });
    const head = el("tr", {}, el("th", { text: T("js.settings.from_to") }));
    wf.statuses.forEach((s) => head.append(el("th", { text: s.label || s.key })));
    t.append(el("thead", {}, head));
    const tb = el("tbody");
    wf.statuses.forEach((from) => {
      const tr = el("tr", {}, el("th", { text: from.label || from.key }));
      wf.statuses.forEach((to) => {
        const td = el("td");
        if (from.key !== to.key) {
          td.append(el("input", { type: "checkbox", "data-tr": from.key + ">" + to.key, checked: wf.transitions.has(from.key + ">" + to.key),
            "aria-label": (from.label || from.key) + " → " + (to.label || to.key) }));
        }
        tr.append(td);
      });
      tb.append(tr);
    });
    t.append(tb);
    box.append(t, el("p", { class: "small muted", text: wf.transitions.size ? T("js.settings.transitions_n", wf.transitions.size) : T("js.settings.transitions_free") }));
  }

  function collect() {
    const statuses = wf.statuses.map((s) => {
      const out = { key: s.key.trim(), label: s.label.trim(), color: s.color, category: s.category };
      if (s.id) out.id = s.id;
      if (s.waits_owner && s.category === "waiting") out.waits_owner = true;
      if (s.queue && s.category === "active") out.queue = true;
      const w = String(s.wip == null ? "" : s.wip).trim();
      if (w !== "") out.wip = Number(w);
      return out;
    });
    const keys = new Set(statuses.map((s) => s.key));
    const transitions = [...wf.transitions].map((p) => p.split(">")).filter(([a, b]) => keys.has(a) && keys.has(b)).map(([from, to]) => ({ from, to }));
    return { name: ed.querySelector("[name=wf-name]").value.trim(), statuses, transitions };
  }

  function loadWF() {
    return Promise.all([api("GET", "/api/v1/meta"), api("GET", "/api/v1/workflows/" + ed.dataset.wf)]).then(([meta, w]) => {
      CATS = meta.categories.map((c) => [c.key, c.label]);
      wf = { statuses: w.statuses.map((s) => Object.assign({}, s, { was: s.key })), transitions: new Set(w.transitions.map((t) => t.from + ">" + t.to)) };
      counts = w.counts || {};
      seen = { name: w.name, statuses: w.statuses, transitions: w.transitions };
      wfNote();
      ed.querySelector("[name=wf-name]").defaultValue = w.name;
      ed.querySelector("[name=wf-name]").value = w.name;
      drawStatuses();
    });
  }

  const catLabel = (k) => (CATS.find((c) => c[0] === k) || [k, k])[1];
  const held = (m) => m.count + (m.archived || 0);
  const putWF = (body) => api("PUT", "/api/v1/workflows/" + ed.dataset.wf, Object.assign(body, { if_seen: seen }));

  function wfNote(text) {
    for (const p of wfSec.querySelectorAll(":scope > .conflict")) p.remove();
    if (!text) return;
    const b = el("button", { type: "button", text: T("js.app.conflict_wf_theirs") });
    b.addEventListener("click", () => loadWF().then(() => { snapshot(wfSec); paint(wfSec, "none"); }).catch(fail));
    wfSec.querySelector("footer").before(el("p", { class: "conflict", role: "alert" }, text + " ", b));
  }
  const seenConflict = (e) => !!(e.data && e.data.code === "err.conflict.seen");
  // набранное остаётся, повтор запишет поверх
  function failWF(e) {
    if (seenConflict(e)) {
      const w = e.data.now, ids = new Set(w.statuses.map((s) => s.id));
      seen = { name: w.name, statuses: w.statuses, transitions: w.transitions };
      for (const s of wf.statuses) if (!ids.has(s.id)) delete s.id; // удалён другими: повтор заведёт заново
      ed.querySelector("[data-plan]").innerHTML = "";
      wfNote(T("js.app.conflict_wf", e.data.changes.join("; ")));
    }
    failIn(wfSec)(e);
  }

  function withBacklog(key) {
    const body = collect();
    const st = key && body.statuses.find((x) => x.key === key);
    if (st) { st.category = "backlog"; delete st.waits_owner; delete st.queue; }
    return body;
  }

  function previewWF() {
    const box = ed.querySelector("[data-plan]");
    return putWF(Object.assign(collect(), { dry_run: true })).then((plan) => {
      box.innerHTML = "";
      const lines = (plan.changes || []).concat((plan.moves || []).filter((m) => held(m) > 0).map((m) => T("js.settings.pv_move", m.from_label, m.to_label, held(m))));
      if (plan.need_backlog) lines.push(T("js.settings.pv_need_backlog", catLabel("backlog")));
      if (lines.length) box.append(el("ul", {}, ...lines.map((c) => el("li", { text: c }))));
      if (!(plan.moves || []).some((m) => held(m) > 0)) box.append(el("p", { class: "small muted", text: T("js.settings.no_moves") }));
    });
  }

  function drawMoves(dlg, plan, keep) {
    const rows = dlg.querySelector("[data-move-rows]");
    rows.innerHTML = "";
    for (const m of (plan.moves || []).filter((x) => held(x) > 0)) {
      if (m.from === m.to) {
        rows.append(el("p", { class: "small", text: T("js.settings.mv_recat", m.from_label, catLabel(m.from_category), catLabel(m.to_category), m.count) }));
        continue;
      }
      const sel = el("select", { "data-from": m.from });
      for (const o of m.options) sel.add(new Option(o.label, o.key, false, o.key === (keep.mapping[m.from] || m.to)));
      rows.append(el("label", {}, el("span", { class: "f-l", text: m.archived
        ? T("js.settings.mv_row_arch", m.from_label, m.count, m.archived) : T("js.settings.mv_row", m.from_label, m.count) }), sel));
    }
    if (plan.need_backlog) {
      const sel = el("select", { "data-backlog": "" });
      // закрытый статус новые карточки не принимает: смена его категории переоткрыла бы сделанные
      const opts = wf.statuses.filter((x) => x.category !== "done" && x.category !== "cancelled");
      const open = opts[0] || wf.statuses[0];
      for (const o of opts.length ? opts : wf.statuses) sel.add(new Option(o.label, o.key, false, o.key === (keep.backlog || open.key)));
      rows.append(el("label", {}, el("span", { class: "f-l", text: T("js.settings.mv_backlog") }), sel),
        el("p", { class: "small muted", text: T("js.settings.mv_backlog_hint", catLabel("backlog")) }));
    }
  }

  function moveDialog(plan) {
    const dlg = document.getElementById("dlg-wf-move"), form = dlg.querySelector("form"), err = dlg.querySelector("[data-dialog-err]");
    const pick = () => {
      const mapping = {};
      dlg.querySelectorAll("select[data-from]").forEach((x) => { mapping[x.dataset.from] = x.value; });
      const b = dlg.querySelector("select[data-backlog]");
      return { mapping, backlog: b ? b.value : "" };
    };
    dlg.querySelector("[data-move-intro]").textContent = T("js.settings.mv_intro");
    err.hidden = true;
    drawMoves(dlg, plan, { mapping: {} });
    return new Promise((resolve, reject) => {
      let busy = false;
      const onSubmit = async (e) => {
        e.preventDefault();
        const btn = form.querySelector("button.primary"), p = pick();
        btn.disabled = true;
        busy = true;
        err.hidden = true;
        try {
          const res = await putWF(Object.assign(withBacklog(p.backlog), { mapping: p.mapping }));
          form.removeEventListener("submit", onSubmit);
          resolve(res);
          dlg.close("ok");
        } catch (ex) {
          if (seenConflict(ex)) { form.removeEventListener("submit", onSubmit); reject(ex); dlg.close(); return; }
          if (!dlg.open) { resolve(null); fail(ex); return; }
          // карточки сдвинулись (409): план перечитан, выбор за человеком
          if (ex.status === 409) {
            const fresh = await putWF(Object.assign(withBacklog(p.backlog), { dry_run: true, mapping: p.mapping })).catch(() => null);
            // выбор для новых карточек остаётся на экране
            if (fresh && p.backlog) fresh.need_backlog = true;
            if (fresh) drawMoves(dlg, fresh, p);
          }
          err.textContent = ex.message;
          err.hidden = false;
          btn.disabled = false;
          btn.focus();
        } finally { busy = false; btn.disabled = false; }
      };
      form.addEventListener("submit", onSubmit);
      // итог скажет сама запись
      dlg.addEventListener("close", () => { form.removeEventListener("submit", onSubmit); if (!busy) resolve(null); }, { once: true });
      openDialog(dlg, "select");
    });
  }

  function wfSaved(plan) {
    say(plan.moved ? T("js.settings.wf_saved_moved", plan.moved) : T("js.settings.wf_saved"));
    ed.querySelector("[data-plan]").innerHTML = "";
    return loadWF().then(() => saved(wfSec));
  }

  async function saveWF(again) {
    const plan = await putWF(Object.assign(collect(), { dry_run: true }));
    if (plan.need_backlog || (plan.moves || []).some((m) => held(m) > 0)) {
      const res = await moveDialog(plan);
      return res && wfSaved(res);
    }
    try {
      return await wfSaved(await putWF(collect()));
    } catch (e) {
      // в пустой на предпросмотре статус попала карточка — план заново
      if (e.status !== 409 || again || seenConflict(e)) throw e;
      return saveWF(true);
    }
  }

  if (ed) {
    loadWF().catch(fail);

    ed.addEventListener("input", (e) => {
      touch(wfSec);
      const tr = e.target.closest("tr[data-i]");
      if (!tr || !e.target.dataset.f || e.target.type === "checkbox") return;
      const s = wf.statuses[Number(tr.dataset.i)];
      const f = e.target.dataset.f;
      if (f === "key") {
        const old = s.key;
        s.key = e.target.value.trim();
        wf.transitions = new Set([...wf.transitions].map((p) => p.split(">").map((k) => (k === old ? s.key : k)).join(">")));
      } else s[f] = e.target.value;
      if (f === "label" || f === "key") drawMatrix();
    });
    ed.addEventListener("change", (e) => {
      touch(wfSec);
      if (e.target.dataset.tr) {
        if (e.target.checked) wf.transitions.add(e.target.dataset.tr);
        else wf.transitions.delete(e.target.dataset.tr);
        drawMatrix();
      } else if (e.target.dataset.f === "category") {
        const st = wf.statuses[Number(e.target.closest("tr").dataset.i)];
        st.category = e.target.value;
        if (st.category !== "waiting") st.waits_owner = false;
        if (st.category !== "active") st.queue = false;
        drawStatuses();
      } else if (e.target.dataset.f === "waits_owner" || e.target.dataset.f === "queue") {
        wf.statuses[Number(e.target.closest("tr").dataset.i)][e.target.dataset.f] = e.target.checked;
      }
    });
    wfSec.addEventListener("click", async (e) => {
      const b = e.target.closest("button");
      if (!b || !ed.contains(b) && !b.dataset.act) return;
      if (b.dataset.mv) {
        touch(wfSec);
        const i = Number(b.closest("tr").dataset.i), j = i + Number(b.dataset.mv);
        if (j < 0 || j >= wf.statuses.length) return;
        [wf.statuses[i], wf.statuses[j]] = [wf.statuses[j], wf.statuses[i]];
        drawStatuses();
      } else if (b.dataset.del !== undefined) {
        touch(wfSec);
        const s = wf.statuses.splice(Number(b.dataset.del), 1)[0];
        wf.transitions = new Set([...wf.transitions].filter((p) => !p.split(">").includes(s.key)));
        drawStatuses();
        if (counts[s.was || s.key]) say(T("js.settings.status_has_cards", s.label, counts[s.was || s.key]));
      } else if (b.dataset.act === "preview-wf") {
        previewWF().catch((x) => (seenConflict(x) ? failWF(x) : fail(x)));
      } else if (b.dataset.act === "save-wf") {
        saveWF().catch(failWF);
      } else if (b.dataset.act === "delete-wf") {
        if (!await yes(T("js.settings.wf_delete_confirm"))) return;
        api("DELETE", "/api/v1/workflows/" + ed.dataset.wf)
          .then(() => { location.href = "/settings/workspace"; }).catch(fail);
      }
    });
  }

  const quickSec = root.querySelector("[data-quick]");
  if (quickSec) quickFilters(quickSec);
  function quickFilters(sec) {
    const project = sec.dataset.quick;
    const list = sec.querySelector("[data-quick-list]");
    // только список: несохранённое в других разделах остаётся
    async function redraw(focus) {
      const r = await TBErr.fetch(location.href, { cache: "no-store" });
      if (!r.ok) return location.reload();
      const fresh = new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-quick-list]");
      if (fresh) list.innerHTML = fresh.innerHTML;
      const to = focus && list.querySelector(focus);
      (to && !to.disabled ? to : sec.querySelector("[data-quick-new]")).focus();
    }
    async function edit(row) {
      const dlg = sec.querySelector("#dlg-quick");
      dlg.querySelector("[data-quick-h]").textContent = T(row ? "js.settings.quick_edit" : "js.settings.quick_new");
      const x = await window.TB.formDialog(dlg, {
        focus: "input[name=name]",
        prepare(f) {
          if (!row) return;
          f.elements.name.value = row.dataset.name;
          f.elements.jql.value = row.dataset.jql;
          f.elements.description.value = row.dataset.desc;
        },
        async submit(f) {
          if (!await TBJql.checkField(f.elements.jql, () => f.requestSubmit())) throw new Error("");
          const b = {};
          new FormData(f).forEach((v, k) => { b[k] = String(v).trim(); });
          // неизменённый запрос не шлём: сервер переписал бы его под видимые статусы
          if (row && b.jql === row.dataset.jql) delete b.jql;
          if (row) return api("PATCH", "/api/v1/quick-filters/" + row.dataset.quickId, b);
          return api("POST", "/api/v1/quick-filters", { project, ...b });
        },
      });
      if (!x) return;
      say(T("js.settings.quick_saved"));
      await redraw('[data-quick-id="' + x.id + '"] [data-quick-edit]');
    }
    sec.addEventListener("click", async (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.hasAttribute("data-quick-new")) return edit(null);
      const row = b.closest("[data-quick-id]");
      if (!row) return;
      const id = row.dataset.quickId;
      try {
        if (b.hasAttribute("data-quick-edit")) return await edit(row);
        const up = b.hasAttribute("data-quick-up");
        if (up || b.hasAttribute("data-quick-down")) {
          await api("PATCH", "/api/v1/quick-filters/" + id, { position: Number(row.dataset.pos) + (up ? -1 : 1) });
          await redraw('[data-quick-id="' + id + '"] [data-quick-' + (up ? "up" : "down") + "]");
        } else if (b.hasAttribute("data-quick-delete")) {
          if (!await yes(T("js.settings.quick_delete", row.dataset.name))) return;
          await api("DELETE", "/api/v1/quick-filters/" + id);
          say(T("js.settings.quick_deleted"));
          await redraw();
        }
      } catch (x) { fail(x); }
    });
  }

  const boxBL = root.querySelector("input[data-board-backlog]");
  const selGroups = root.querySelector("select[data-board-groups]");
  const saveBoard = root.querySelector("[data-board-save]");
  const cols = root.querySelector("[data-board-cols]");
  const colsNow = () => !cols ? [] : [...cols.children].map((li) => ({ status: li.dataset.colStatus, shown: li.querySelector("[data-col-shown]").checked }));
  let colsSaved = JSON.stringify(colsNow()), colsReset = false;
  if (cols) {
    const sec = cols.closest("[data-sec]");
    const moved = () => { colsReset = false; touch(sec); };
    cols.addEventListener("change", () => { colsReset = false; });
    cols.addEventListener("click", (e) => {
      const b = e.target.closest("[data-col-up], [data-col-down]");
      if (!b) return;
      const li = b.closest("li"), up = b.hasAttribute("data-col-up");
      const other = up ? li.previousElementSibling : li.nextElementSibling;
      if (!other) return;
      cols.insertBefore(up ? li : other, up ? other : li);
      b.focus();
      moved();
    });
    let dragged = null;
    cols.addEventListener("dragstart", (e) => {
      dragged = e.target.closest("li");
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", dragged.dataset.colStatus);
    });
    cols.addEventListener("dragover", (e) => {
      const li = e.target.closest("li");
      if (!dragged || !li) return;
      e.preventDefault();
      if (li === dragged) return;
      const r = li.getBoundingClientRect();
      const ref = e.clientY > r.top + r.height / 2 ? li.nextElementSibling : li;
      if (ref === dragged || dragged.nextElementSibling === ref) return;
      cols.insertBefore(dragged, ref);
      moved();
    });
    cols.addEventListener("drop", (e) => e.preventDefault());
    cols.addEventListener("dragend", () => { dragged = null; });
    const reset = sec.querySelector("[data-cols-reset]");
    if (reset) {
      reset.addEventListener("click", () => {
        [...cols.children].sort((a, b) => a.dataset.pos - b.dataset.pos).forEach((li) => {
          li.querySelector("[data-col-shown]").checked = li.dataset.default === "true";
          cols.append(li);
        });
        colsReset = true;
        touch(sec);
      });
    }
  }
  if (saveBoard) {
    saveBoard.addEventListener("click", () => {
      const body = { show_backlog: boxBL.checked, collapse_groups: selGroups.value === "shut" };
      const now = JSON.stringify(colsNow());
      // untouched columns are not sent: saving a neighbour must not pin the default board
      if (colsReset) body.columns = null;
      else if (now !== colsSaved) body.columns = JSON.parse(now);
      api("PUT", "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/board", body)
        .then(() => { colsSaved = now; colsReset = false; say(T("js.settings.board_saved")); saved(boxBL.closest("[data-sec]")); }).catch(failIn(boxBL.closest("[data-sec]")));
    });
  }

  const saveLaunch = root.querySelector("[data-launch-save]");
  if (saveLaunch) {
    const sec = saveLaunch.closest("[data-sec]"), on = sec.querySelector("[data-launch-on]"), limit = sec.querySelector("[data-launch-limit]");
    saveLaunch.addEventListener("click", () => {
      api("PUT", "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/launch", { enabled: on.checked, limit: Number(limit.value) })
        .then(() => { say(T("js.settings.launch_saved")); saved(sec); }).catch(failIn(sec));
    });
  }

  // пункты пишутся в задачах
  const clBox = root.querySelector("[data-cl-editors]");
  const CL_FIELDS = ["cf_dor", "cf_dod"];
  let clDraft = {};

  function clDraw() {
    clBox.innerHTML = "";
    const dis = !!document.querySelector("#general input[name=name]:disabled");
    for (const key of CL_FIELDS) {
      const c = clDraft[key];
      if (!c) continue;
      const on = el("input", { type: "checkbox", "data-cl-on": "", "data-track": "", checked: c.enabled, disabled: dis, "aria-label": c.name });
      const mode = el("select", { "data-cl-mode": "", "data-track": "", disabled: dis || !c.enabled, "aria-label": T("js.settings.cl_mode") + ": " + c.name });
      for (const m of ["none", "warn", "block"]) mode.add(new Option(T("js.settings.cl_mode_" + m), m, false, m === c.mode));
      clBox.append(el("div", { class: "ps-opt", "data-cl": key },
        el("label", { class: "sw cl-sw" }, on, " " + c.name),
        el("div", { class: "t" }, el("span", { text: T("js.settings.cl_desc_" + key) })),
        el("label", { class: "small muted" }, T("js.settings.cl_mode") + " ", mode)));
    }
    snapshot(clBox.closest("[data-sec]"));
  }

  function clLoad() {
    return api("GET", "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/checklists").then((v) => {
      clDraft = {};
      for (const k of CL_FIELDS) if (v[k]) clDraft[k] = { name: v[k].name, enabled: !!v[k].enabled, mode: v[k].mode || "none" };
      clDraw();
    }).catch(fail);
  }

  if (clBox) {
    clLoad();
    clBox.addEventListener("change", (e) => {
      const row = e.target.closest("[data-cl]");
      if (!row) return;
      const c = clDraft[row.dataset.cl];
      if (e.target.matches("[data-cl-on]")) {
        c.enabled = e.target.checked;
        row.querySelector("[data-cl-mode]").disabled = !c.enabled;
      } else if (e.target.matches("[data-cl-mode]")) c.mode = e.target.value;
    });
    const clSave = root.querySelector("[data-cl-save]");
    if (clSave) clSave.addEventListener("click", () => {
      const body = {};
      for (const k of CL_FIELDS) if (clDraft[k]) body[k] = { enabled: clDraft[k].enabled, mode: clDraft[k].mode };
      api("PUT", "/api/v1/projects/" + encodeURIComponent(PROJECT) + "/checklists", body)
        .then(() => { say(T("js.settings.cl_saved")); return clLoad(); })
        .then(() => paint(clBox.closest("[data-sec]"), "saved")).catch(failIn(clBox.closest("[data-sec]")));
    });
  }

  const pick = root.querySelector("[data-project-pick]");
  if (pick) pick.addEventListener("change", () => { location.href = "/settings/projects/" + encodeURIComponent(pick.value); });

  root.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b || b.closest("[data-sec=workflows]")) return;
    const lb = b.closest("tr[data-label]");
    const p = lb ? labelAction(b.dataset.act, lb) : b.dataset.act.startsWith("demo-") ? demoAction(b) : PROJECT ? projectAction(b.dataset.act) : null;
    if (p && p.catch) p.catch(b.dataset.act === "save-project" ? failIn(b.closest("[data-sec]")) : fail);
  });

  const side = [...root.querySelectorAll(".ps-side a[href^='#']")];
  const lit = (id) => side.forEach((a) => a.classList.toggle("on", a.getAttribute("href") === "#" + id));
  if ("IntersectionObserver" in window) {
    const io = new IntersectionObserver((es) => {
      const top = es.filter((x) => x.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)[0];
      if (top) lit(top.target.id);
    }, { rootMargin: "-20% 0px -65% 0px" });
    root.querySelectorAll(".ps-sec[id]").forEach((x) => io.observe(x));
  }
  side.forEach((a) => a.addEventListener("click", () => lit(a.getAttribute("href").slice(1))));

  const screen = root.querySelector("[data-field-screen]");
  if (screen) fieldScreen(screen);

  // one row of the configuration is a whole row: a save sends every line set for the chosen scope
  function fieldScreen(sec) {
    const body = sec.querySelector("tbody"), type = sec.querySelector("[data-fs-type]"), all = sec.querySelector("[data-fs-reset-all]");
    const readonly = sec.hasAttribute("data-readonly");
    const rows = new Map([...body.rows].map((tr) => [tr.dataset.fs, tr]));
    const url = (t) => "/api/v1/field-config?project=" + encodeURIComponent(sec.dataset.project) + "&type=" + encodeURIComponent(t);
    let d = JSON.parse(sec.dataset.fieldScreen), pending = 0, chain = Promise.resolve();
    const own = (f) => f.source === (d.type ? "project+type" : "project");
    const field = (key) => d.fields.find((f) => f.key === key);
    const entry = (f, pos) => (f.locked ? { key: f.key, pos } : { key: f.key, on_create: f.on_create, on_view: f.on_view, required: f.required, pos });
    const kept = (without) => d.fields.filter((f) => own(f) && f.key !== without).map((f) => entry(f, d.ordered ? f.pos : 0));

    function paintRows() {
      const focus = document.activeElement;
      d.fields.forEach((f, i) => {
        const tr = rows.get(f.key);
        if (!tr) return;
        if (body.rows[i] !== tr) body.insertBefore(tr, body.rows[i] || null);
        tr.classList.toggle("inh", !own(f));
        const can = { on_create: f.creatable, on_view: true, required: f.requirable };
        tr.querySelectorAll("[data-fs-flag]").forEach((c) => {
          c.checked = f[c.dataset.fsFlag];
          c.disabled = readonly || f.locked || !can[c.dataset.fsFlag];
        });
        tr.querySelectorAll("button").forEach((b) => { b.hidden = readonly; });
        tr.querySelector("[data-fs-reset]").disabled = !own(f);
      });
      if (all) all.disabled = !d.own;
      if (focus && body.contains(focus)) {
        if (focus.disabled) focus.closest("tr").querySelector("button, input:not(:disabled)").focus();
        else focus.focus();
      }
    }

    // saves go one after another; the table is redrawn from the answer of the last one
    function run(request) {
      pending++;
      chain = chain.then(request).then((next) => {
        d = next;
        if (!--pending) paintRows();
      }).catch(async (e) => {
        pending--;
        fail(e);
        d = await api("GET", url(type.value)).catch(() => d);
        paintRows();
      });
      return chain;
    }
    const save = (fields) => run(async () => {
      const next = await api("PUT", url(d.type), { fields: fields() });
      paint(sec, "saved");
      return next;
    });

    sec.addEventListener("change", (e) => {
      if (e.target === type) {
        const t = type.value;
        body.inert = true;
        run(() => api("GET", url(t))).then(() => { body.inert = false; });
        return;
      }
      const flag = e.target.dataset.fsFlag, on = e.target.checked;
      if (!flag) return;
      const key = e.target.closest("tr").dataset.fs;
      save(() => {
        const f = { ...field(key), [flag]: on };
        // what is required has to be on the create form
        if (flag === "required" && on) f.on_create = true;
        if (flag === "on_create" && !on) f.required = false;
        return [...kept(key), entry(f, own(f) && d.ordered ? f.pos : 0)];
      });
    });
    sec.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b === all) { save(() => []); return; }
      const tr = b.closest("tr");
      if (b.hasAttribute("data-fs-reset")) { save(() => kept(tr.dataset.fs)); return; }
      const up = b.dataset.fsMv === "-1", other = up ? tr.previousElementSibling : tr.nextElementSibling;
      if (!other) return;
      body.insertBefore(up ? tr : other, up ? other : tr);
      b.focus();
      const order = [...body.rows].map((r) => r.dataset.fs);
      // 9000 keeps the watchers after the fields added later
      save(() => order.map((key, i) => {
        const f = field(key), pos = key === "watchers" && i === order.length - 1 ? 9000 : (i + 1) * 10;
        return own(f) ? entry(f, pos) : { key, pos };
      }));
    });
    paintRows();
  }

  const projectTypes = root.querySelector("[data-project-types]");
  if (projectTypes) projectTypeSettings(projectTypes);

  function projectTypeSettings(sec) {
    const save = sec.querySelector("[data-types-save]"), def = sec.querySelector("[data-type-default]");
    const ticked = () => [...sec.querySelectorAll("[name=type]")].filter((i) => i.checked).map((i) => i.value);
    // the default is chosen from the ticked ones
    const offer = () => {
      const on = ticked();
      [...def.options].forEach((o) => { o.hidden = o.disabled = !on.includes(o.value); });
      if (def.selectedOptions[0]?.disabled) def.value = [...def.options].find((o) => !o.disabled)?.value ?? def.value;
    };
    sec.addEventListener("change", offer);
    offer();
    if (save) save.addEventListener("click", async () => {
      try {
        // only the ticks changed here are applied: the set may have changed since the page was read
        const at = "/api/v1/projects/" + encodeURIComponent(sec.dataset.projectTypes) + "/issue-types";
        const set = await api("GET", at);
        const changedTicks = [...sec.querySelectorAll("[name=type]")].filter((i) => valOf(i) !== i.dataset.orig);
        const types = set.types.filter((t) => !changedTicks.some((i) => i.value === t))
          .concat(changedTicks.filter((i) => i.checked).map((i) => i.value));
        await api("PUT", at, { types, default: changed(def) || !types.includes(set.default) ? def.value : "" });
        // the other sections list the types of the project
        saved(sec);
        location.reload();
      } catch (e) { failIn(sec)(e); }
    });
  }

  const typeList = root.querySelector("[data-types]");
  if (typeList) typeSettings(typeList);

  function typeSettings(list) {
    const dlg = document.getElementById("dlg-type"), form = dlg.querySelector("form"), preview = dlg.querySelector("[data-preview]");
    const url = (key) => "/api/v1/issue-types/" + encodeURIComponent(key);
    const reload = () => { history.replaceState(null, "", location.pathname + location.search + "#types"); location.reload(); };
    const scopeList = dlg.querySelector("[data-projects]");
    const scope = () => form.querySelector("[name=scope]:checked")?.value;
    const ticks = () => [...scopeList.querySelectorAll("input")];
    const picked = () => form.querySelector("[name=icon]:checked");
    const show = () => {
      scopeList.hidden = scope() !== "chosen";
      dlg.querySelector("[data-icons]").style.setProperty("--ti", form.elements.color.value);
      const svg = picked()?.parentElement.querySelector("svg");
      preview.replaceChildren(...(svg ? [svg.cloneNode(true)] : []));
      dlg.querySelector("[data-preview-name]").textContent = form.elements.name.value;
    };
    form.addEventListener("input", show);
    form.addEventListener("change", show);

    // one project at a time: the set of each is saved whole
    async function put(key, type, on) {
      const at = "/api/v1/projects/" + encodeURIComponent(key) + "/issue-types";
      try {
        const set = await api("GET", at);
        const types = set.types.filter((t) => t !== type);
        await api("PUT", at, { types: on ? types.concat(type) : types });
      } catch (e) {
        const name = ticks().find((i) => i.value === key).parentElement.textContent.trim();
        throw new Error(name + ": " + e.message);
      }
    }

    async function edit(row) {
      let key = row && row.dataset.type, had = row ? JSON.parse(row.dataset.projects) : [];
      const was = row ? { name: row.dataset.name, color: row.dataset.color, level: row.dataset.level, icon: row.dataset.icon } : null;
      let wrote = false;
      await saving;
      const done = await window.TB.formDialog(dlg, {
        focus: "[name=name]",
        prepare() {
          dlg.querySelectorAll("[data-type-h]").forEach((n) => { n.hidden = n.dataset.typeH !== (row ? "edit" : "new"); });
          form.elements.name.value = was ? was.name : "";
          form.elements.color.value = was ? was.color : "#3d7be6";
          form.elements.level.value = was ? was.level : "1";
          form.querySelectorAll("[name=icon]").forEach((i) => { i.checked = i.value === (was ? was.icon : "list"); });
          const all = had.length > 0 && had.length === ticks().length;
          form.querySelectorAll("[name=scope]").forEach((i) => { i.checked = i.value === (all ? "all" : "chosen"); });
          ticks().forEach((i) => { i.checked = had.includes(i.value); });
          show();
        },
        async submit() {
          const f = form.elements, body = {};
          if (!was || f.name.value !== was.name) body.name = f.name.value;
          if (!was || f.color.value !== was.color) body.color = f.color.value;
          if (!was || f.level.value !== was.level) body.level = Number(f.level.value);
          if (picked() && (!was || picked().value !== was.icon)) body.icon = picked().value;
          // a retry after a refused project must not create the type twice
          if (!key) { key = (await api("POST", "/api/v1/issue-types", body)).key; wrote = true; }
          else if (Object.keys(body).length) { await api("PATCH", url(key), body); wrote = true; }
          const want = ticks().filter((i) => scope() === "all" || i.checked).map((i) => i.value);
          for (const p of new Set(had.concat(want))) {
            if (had.includes(p) === want.includes(p)) continue;
            await put(p, key, want.includes(p));
            wrote = true;
            had = want.includes(p) ? had.concat(p) : had.filter((x) => x !== p);
          }
        },
      });
      // a project may refuse after the type is saved
      if (done || wrote) reload();
    }

    const active = () => [...list.querySelectorAll("li[data-type]:not(.archived)")];
    let saving = Promise.resolve();
    const saveOrder = () => {
      saving = saving.then(() => api("PUT", "/api/v1/issue-types/order", { keys: active().map((li) => li.dataset.type) })).catch(fail);
    };
    list.addEventListener("click", async (e) => {
      const b = e.target.closest("button"), li = b && b.closest("li");
      if (!li) return;
      try {
        if (b.hasAttribute("data-type-mv")) {
          const up = b.dataset.typeMv === "-1", other = up ? li.previousElementSibling : li.nextElementSibling;
          if (!other || other.classList.contains("archived")) return;
          list.insertBefore(up ? li : other, up ? other : li);
          b.focus();
          saveOrder();
        } else if (b.hasAttribute("data-type-edit")) await edit(li);
        else if (b.hasAttribute("data-type-archive")) {
          if (!await yes(Tn("js.settings.type_archive", li.dataset.usage, li.dataset.name))) return;
          await saving;
          await api("PATCH", url(li.dataset.type), { archived: true });
          reload();
        } else if (b.hasAttribute("data-type-restore")) {
          await saving;
          await api("PATCH", url(li.dataset.type), { archived: false });
          reload();
        }
      } catch (err) { fail(err); }
    });
    dragOrder(list, "type", saveOrder);
    root.querySelector("[data-type-new]").addEventListener("click", () => edit(null).catch(fail));
  }

  // rows of a list are dragged into place; the archived ones stay last
  function dragOrder(list, key, done) {
    let dragged = null, before = [];
    list.addEventListener("dragstart", (e) => {
      before = [...list.children];
      dragged = e.target.closest("li");
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData("text/plain", dragged.dataset[key]);
    });
    list.addEventListener("dragover", (e) => {
      const li = e.target.closest("li");
      if (!dragged || !li || li.classList.contains("archived")) return;
      e.preventDefault();
      if (li === dragged) return;
      const r = li.getBoundingClientRect();
      const ref = e.clientY > r.top + r.height / 2 ? li.nextElementSibling : li;
      if (ref !== dragged && dragged.nextElementSibling !== ref) list.insertBefore(dragged, ref);
    });
    list.addEventListener("drop", (e) => e.preventDefault());
    list.addEventListener("dragend", (e) => {
      dragged = null;
      if (e.dataTransfer.dropEffect === "none") list.append(...before);
      else done();
    });
  }

  const fieldList = root.querySelector("[data-fields]");
  if (fieldList) fieldSettings(fieldList);

  function fieldSettings(list) {
    const dlg = document.getElementById("dlg-field"), form = dlg.querySelector("form"), opts = dlg.querySelector("[data-options]");
    const url = (key) => "/api/v1/fields/" + encodeURIComponent(key);
    const reload = () => { history.replaceState(null, "", location.pathname + location.search + "#fields"); location.reload(); };
    const showType = () => dlg.querySelectorAll("[data-for-type]").forEach((n) => { n.hidden = !n.dataset.forType.split(" ").includes(form.elements.type.value); });
    const optionRow = (o) => {
      const li = el("li", { "data-id": o.id || "", "data-color": o.color || "" },
        el("button", { type: "button", "data-option-mv": "-1", "aria-label": T("js.settings.up"), text: "↑" }),
        el("button", { type: "button", "data-option-mv": "1", "aria-label": T("js.settings.down"), text: "↓" }),
        el("input", { value: o.name || "", maxlength: 60, "aria-label": T("js.settings.option_name"), autocomplete: "off" }));
      if (o.id) li.append(el("label", { class: "check small" }, el("input", { type: "checkbox", checked: !!o.archived }), " " + T("js.settings.option_archived")));
      li.append(el("button", { type: "button", "data-option-del": true, class: "danger", "aria-label": T("js.settings.option_remove"), title: T("js.settings.option_remove"), text: "×" }));
      return li;
    };
    const options = () => [...opts.children].map((li) => {
      const archived = li.querySelector("input[type=checkbox]");
      return { id: li.dataset.id, color: li.dataset.color, name: li.querySelector("input:not([type=checkbox])").value.trim(), archived: !!archived && archived.checked };
    }).filter((o) => o.id || o.name);
    opts.addEventListener("click", (e) => {
      const li = e.target.closest("li");
      if (e.target.matches("[data-option-del]")) {
        const next = li.nextElementSibling || li.previousElementSibling;
        li.remove();
        (next ? next.querySelector("input") : dlg.querySelector("[data-option-add]")).focus();
      }
      else if (e.target.matches("[data-option-mv]")) {
        const up = e.target.dataset.optionMv === "-1", other = up ? li.previousElementSibling : li.nextElementSibling;
        if (!other) return;
        opts.insertBefore(up ? li : other, up ? other : li);
        e.target.focus();
      }
    });
    const addOption = () => { const li = optionRow({}); opts.append(li); li.querySelector("input").focus(); };
    dlg.querySelector("[data-option-add]").addEventListener("click", addOption);
    // Enter in a name asks for the next option, not for saving the field
    opts.addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target.matches("input")) { e.preventDefault(); addOption(); } });
    form.elements.type.addEventListener("change", showType);

    const scopeList = dlg.querySelector("[data-projects]"), kept = dlg.querySelector("[data-kept]");
    const scope = () => form.querySelector("[name=scope]:checked")?.value;
    const ticks = () => [...scopeList.querySelectorAll("input")];
    // what the field was opened with: its projects (null — all) and the issues holding a value in each
    let had = null, used = {}, opened = "";
    const choice = () => JSON.stringify([scope() || "", ticks().filter((i) => i.checked).map((i) => i.value)]);
    const showScope = () => {
      scopeList.hidden = scope() !== "chosen";
      const on = new Set(ticks().filter((i) => i.checked).map((i) => i.value));
      const lost = scope() !== "chosen" ? 0 : Object.entries(used)
        .filter(([p]) => (!had || had.includes(p)) && !on.has(p)).reduce((n, [, c]) => n + c, 0);
      kept.hidden = !lost;
      kept.textContent = lost ? T("js.settings.field_kept", lost) : "";
    };
    dlg.querySelector(".f-projects").addEventListener("change", showScope);

    async function edit(key) {
      const load = async () => (await window.TB.apiAll("/api/v1/fields?archived=1")).find((x) => x.key === key);
      const plain = (n) => (n == null ? "" : Number(n).toLocaleString("en-US", { useGrouping: false, maximumFractionDigits: 20 }));
      const seenOf = (x) => ({ name: x.name, options: (x.options || []).map((o) => ({ id: o.id, name: o.name, color: o.color || "", archived: !!o.archived })),
        min: plain(x.min), max: plain(x.max), multiline: !!x.multiline,
        projects: x.projects || null });
      let f = null;
      if (key) {
        await saving;
        f = await load();
        if (!f) return reload();
      }
      let seen = f && seenOf(f);
      const done = await window.TB.formDialog(dlg, {
        focus: "[name=name]",
        prepare() {
          dlg.querySelectorAll("[data-field-h]").forEach((n) => { n.hidden = n.dataset.fieldH !== (f ? "edit" : "new"); });
          form.elements.type.disabled = !!f;
          opts.replaceChildren(...((f && f.options) || []).map(optionRow));
          const row = f && list.querySelector('li[data-field="' + f.key + '"]');
          had = f ? f.projects || null : null;
          used = row ? JSON.parse(row.dataset.used) || {} : {};
          form.querySelectorAll("[name=scope]").forEach((i) => { i.checked = !!f && (i.value === "chosen") === !!had; });
          ticks().forEach((i) => {
            i.checked = !!had && had.includes(i.value);
            // an archived project is offered only to the field that already has it
            i.closest("li").hidden = i.closest("li").hasAttribute("data-archived") && !i.checked;
          });
          opened = choice();
          showScope();
          if (f) {
            form.elements.name.value = f.name;
            form.elements.type.value = f.type;
            form.elements.multiline.checked = !!f.multiline;
            form.elements.min.value = plain(f.min);
            form.elements.max.value = plain(f.max);
          }
          showType();
        },
        submit() {
          const type = form.elements.type.value, body = { name: form.elements.name.value };
          if (!f) body.type = type;
          // an untouched choice is not sent: the page may not know a project the field has got since
          if (!f || choice() !== opened) {
            const chosen = ticks().filter((i) => i.checked).map((i) => i.value);
            if (!scope() || scope() === "chosen" && !chosen.length) return Promise.reject(new Error(T("js.settings.field_pick")));
            const unlisted = (had || []).filter((p) => !ticks().some((i) => i.value === p));
            body.projects = scope() === "all" ? null : chosen.concat(unlisted);
          }
          if (type === "text") body.multiline = form.elements.multiline.checked;
          if (type === "number") { body.min = form.elements.min.value.trim(); body.max = form.elements.max.value.trim(); }
          if (type === "select" || type === "multiselect") body.options = options();
          if (!f) return api("POST", "/api/v1/fields", body);
          body.if_seen = { ...seen };
          if (!("projects" in body)) delete body.if_seen.projects;
          return api("PATCH", url(f.key), body).catch(async (e) => {
            if (!(e.data && e.data.code === "err.conflict.seen")) throw e;
            const now = await load();
            if (now) seen = seenOf(now);
            throw new Error(T("js.settings.field_conflict"));
          });
        },
      });
      if (done) reload();
    }

    const active = () => [...list.querySelectorAll("li[data-field]:not(.archived)")];
    // rows move in place, so the buttons stay under the pointer
    let saving = Promise.resolve();
    const saveOrder = () => {
      saving = saving.then(() => api("PUT", "/api/v1/fields/order", { keys: active().map((li) => li.dataset.field) })).catch(fail);
    };
    list.addEventListener("click", async (e) => {
      const b = e.target.closest("button"), li = b && b.closest("li");
      if (!li) return;
      try {
        if (b.hasAttribute("data-field-mv")) {
          const up = b.dataset.fieldMv === "-1", other = up ? li.previousElementSibling : li.nextElementSibling;
          if (!other || other.classList.contains("archived")) return;
          list.insertBefore(up ? li : other, up ? other : li);
          b.focus();
          saveOrder();
        } else if (b.hasAttribute("data-field-edit")) await edit(li.dataset.field);
        else if (b.hasAttribute("data-field-archive")) {
          if (!await yes(Tn("js.settings.field_archive", li.dataset.usage, li.dataset.name))) return;
          await saving;
          await api("DELETE", url(li.dataset.field));
          reload();
        } else if (b.hasAttribute("data-field-delete")) {
          const n = li.dataset.usage;
          const lost = n === "0" ? T("js.settings.field_delete_unused") : Tn("js.settings.field_delete", n);
          if (!await yes(T("js.settings.field_delete_ask", li.dataset.name) + " " + lost, { danger: true })) return;
          await saving;
          await api("DELETE", url(li.dataset.field) + "?forever=1&type=" + li.dataset.type + "&issues=" + n);
          reload();
        } else if (b.hasAttribute("data-field-restore")) {
          await saving;
          await api("PATCH", url(li.dataset.field), { archived: false });
          reload();
        }
      } catch (err) { fail(err); }
    });
    dragOrder(list, "field", saveOrder);
    root.querySelector("[data-field-new]").addEventListener("click", () => edit(null).catch(fail));
  }

  const { slug, keyedDialog: dlgOf } = window.TB;
  const C = window.TB.creators;
  C.project = async () => {
    const p = await window.TB.newProject();
    if (p) { say(T("js.settings.project_created")); setTimeout(() => { location.href = "/settings/projects/" + encodeURIComponent(p.key || ""); }, 600); }
  };
  C.label = async () => {
    const l = await dlgOf("dlg-label", { submit: (d) => api("POST", "/api/v1/labels", d) });
    if (l) done(T("js.settings.label_created"))();
  };
  C.workflow = async () => {
    const w = await dlgOf("dlg-workflow", { submit: (d) => api("POST", "/api/v1/workflows", { name: d.name, copy_from: Number(d.copy_from) }) });
    if (w) location.href = "/settings/workspace?wf=" + w.id + "#workflows";
  };
  C.status = async () => {
    if (!wf) return;
    const d = document.getElementById("dlg-status");
    const sel = d.querySelector("[data-cats]");
    if (!sel.options.length) CATS.forEach(([k, l]) => sel.add(new Option(l, k)));
    const st = await dlgOf("dlg-status", { focus: "label", prepare(f) { f.elements.category.value = "active"; }, submit: async (x) => x });
    if (!st) return;
    let key = slug(st.label.toLowerCase().replace(/[\s.-]+/g, "_"), "_").replace(/^[^a-z]+/, "") || "status";
    key = key.slice(0, 36);
    const taken = new Set(wf.statuses.map((x) => x.key));
    for (let n = 2, base = key; taken.has(key); n++) key = base + "_" + n;
    wf.statuses.push({ key, label: st.label, color: st.color, category: st.category, isNew: true });
    drawStatuses();
    touch(wfSec);
    say(T("js.settings.status_added", st.label));
  };
})();
