// «Проекты и процессы»: проекты, редактор процесса с матрицей переходов,
// предпросмотр и применение переезда карточек, метки. Всё через REST /api;
// после изменения страница перечитывается целиком.
(function () {
  "use strict";
  const T = window.t; // сообщения каталога (i18n.js)
  const root = document.querySelector("[data-settings]");
  if (!root) return;
  const OWNER = document.body.dataset.owner || "";
  const toast = document.getElementById("toast");
  let CATS = []; // [ключ, подпись] из /api/meta (categories): порядок, подписи и цвета — на сервере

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
    const r = await fetch(url, opt);
    if (r.status === 401) {
      location.href = "/login?next=" + encodeURIComponent(location.pathname + location.search);
      throw new Error(T("js.settings.login_needed"));
    }
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(data.error || r.statusText);
      err.status = r.status;
      err.data = data;
      throw err;
    }
    return data;
  }

  const done = (msg) => () => { say(msg); setTimeout(() => location.reload(), 600); };
  const fail = (e) => say(e.message, true);
  const el = (tag, attrs, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (k === "text") n.textContent = v;
      else if (v !== false && v != null) n.setAttribute(k, v === true ? "" : v);
    }
    kids.forEach((k) => n.append(k));
    return n;
  };
  const changed = (inp) => inp.value !== inp.defaultValue;

  // ---------- план переезда карточек ----------
  // renderPlan рисует изменения и переезды; у каждого переезда — выбор, куда.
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

  // ---------- проекты ----------
  root.addEventListener("change", (e) => {
    const sel = e.target.closest("tr[data-project] select[name=workflow]");
    if (!sel) return;
    const tr = sel.closest("tr");
    const key = tr.dataset.project;
    const box = tr.nextElementSibling.querySelector("[data-plan]");
    const wid = Number(sel.value);
    if (wid === Number(tr.dataset.workflow)) { tr.nextElementSibling.hidden = true; return; }
    api("POST", "/api/projects/" + encodeURIComponent(key) + "/workflow", { workflow_id: wid, dry_run: true, author: OWNER })
      .then((plan) => {
        tr.nextElementSibling.hidden = false;
        renderPlan(box, plan, (mapping) => {
          api("POST", "/api/projects/" + encodeURIComponent(key) + "/workflow", { workflow_id: wid, mapping, author: OWNER })
            .then((p) => done(T("js.settings.wf_changed", p.moved))()).catch(fail);
        }, T("js.settings.change_wf"));
      }).catch(fail);
  });

  async function projectAction(act, tr) {
    const key = tr.dataset.project;
    const url = "/api/projects/" + encodeURIComponent(key);
    if (act === "save-project") {
      const body = { author: OWNER };
      const name = tr.querySelector("[name=name]"), color = tr.querySelector("[name=color]"), prefix = tr.querySelector("[name=prefix]");
      if (changed(name)) body.name = name.value.trim();
      if (changed(color)) body.color = color.value;
      if (changed(prefix)) {
        body.prefix = prefix.value.trim().toUpperCase();
        if (!confirm(T("js.settings.prefix_confirm", body.prefix))) return;
      }
      if (!("name" in body) && !("color" in body) && !("prefix" in body)) return say(T("js.settings.nothing_to_save"));
      return api("PATCH", url, body).then(done(T("js.settings.project_saved")));
    }
    if (act === "archive") {
      try {
        return await api("POST", url + "/archive", { author: OWNER }).then(done(T("js.settings.project_archived")));
      } catch (e) {
        if (!(e.data && e.data.confirm_required)) throw e;
        const list = (e.data.tasks || []).map((t) => "#" + t.id + " " + t.title + " — " + (t.status_label || t.status)).join("\n");
        if (!confirm(T("js.settings.archive_confirm", e.data.count, list))) return;
        return api("POST", url + "/archive", { author: OWNER, confirm: true }).then(done(T("js.settings.project_archived")));
      }
    }
    if (act === "unarchive") return api("POST", url + "/unarchive", { author: OWNER }).then(done(T("js.settings.project_restored")));
    if (act === "delete-project") {
      const total = Number(tr.dataset.total);
      let q = "?author=" + encodeURIComponent(OWNER);
      if (total > 0) {
        const typed = prompt(T("js.settings.delete_prompt", total));
        if (typed === null) return;
        q += "&delete_tasks=" + encodeURIComponent(typed.trim());
      } else if (!confirm(T("js.settings.delete_empty", key))) return;
      return api("DELETE", url + q).then(done(T("js.settings.project_deleted")));
    }
  }

  // ---------- метки ----------
  async function labelAction(act, tr) {
    const key = tr.dataset.label;
    const url = "/api/labels/" + encodeURIComponent(key);
    if (act === "save-label") {
      const body = { author: OWNER };
      for (const f of ["name", "color", "description"]) {
        const inp = tr.querySelector("[name=" + f + "]");
        if (changed(inp)) body[f] = inp.value.trim();
      }
      if (Object.keys(body).length === 1) return say(T("js.settings.nothing_to_save"));
      return api("PATCH", url, body).then(done(T("js.settings.label_saved")));
    }
    if (act === "merge-label") {
      const into = tr.querySelector("[name=into]").value;
      if (!into) return say(T("js.settings.pick_merge"), true);
      if (!confirm(T("js.settings.merge_confirm", key, into, tr.dataset.usage, key, into, key))) return;
      return api("POST", url + "/merge", { into, author: OWNER }).then((l) => done(l.skipped_archived
        ? T("js.settings.merged_archived", l.skipped_archived, key) : T("js.settings.merged"))());
    }
    if (act === "delete-label") {
      const n = Number(tr.dataset.usage);
      if (!confirm(n ? T("js.settings.label_delete_used", key, n) : T("js.settings.label_delete", key))) return;
      return api("DELETE", url + "?confirm=" + n + "&author=" + encodeURIComponent(OWNER)).then((r) => done(r.skipped_archived
        ? T("js.settings.label_removed_archived", r.skipped_archived) : T("js.settings.label_deleted"))());
    }
  }

  // ---------- редактор процесса ----------
  const ed = root.querySelector(".wf-editor");
  let wf = null; // { statuses: [...], transitions: Set("from>to") }
  let counts = {};

  function drawStatuses() {
    const tb = ed.querySelector("[data-statuses]");
    tb.innerHTML = "";
    wf.statuses.forEach((s, i) => {
      const cat = el("select", { "data-f": "category", "aria-label": T("js.settings.category") });
      CATS.forEach(([k, l]) => cat.add(new Option(l, k, false, k === s.category)));
      const n = counts[s.key] || 0;
      tb.append(el("tr", { "data-i": i },
        el("td", {}, el("button", { type: "button", "data-mv": "-1", "aria-label": T("js.settings.up"), text: "↑" }),
          el("button", { type: "button", "data-mv": "1", "aria-label": T("js.settings.down"), text: "↓" })),
        el("td", {}, s.isNew ? el("input", { "data-f": "key", value: s.key, size: 14, placeholder: T("js.settings.key_ph"), "aria-label": T("js.settings.key") }) : el("code", { text: s.key })),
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

  // collect — процесс из редактора в форму для PUT.
  function collect() {
    const statuses = wf.statuses.map((s) => {
      const out = { key: s.key.trim(), label: s.label.trim(), color: s.color, category: s.category };
      if (s.waits_owner && s.category === "waiting") out.waits_owner = true;
      if (s.queue && s.category === "active") out.queue = true;
      const w = String(s.wip == null ? "" : s.wip).trim();
      if (w !== "") out.wip = Number(w);
      return out;
    });
    const keys = new Set(statuses.map((s) => s.key));
    const transitions = [...wf.transitions].map((p) => p.split(">")).filter(([a, b]) => keys.has(a) && keys.has(b)).map(([from, to]) => ({ from, to }));
    return { name: ed.querySelector("[name=wf-name]").value.trim(), statuses, transitions, author: OWNER };
  }

  function saveWF(dry, mapping) {
    const body = collect();
    body.dry_run = dry;
    if (mapping) body.mapping = mapping;
    const box = ed.querySelector("[data-plan]");
    return api("PUT", "/api/workflows/" + ed.dataset.wf, body).then((plan) => {
      if (!dry) return done(plan.moved ? T("js.settings.wf_saved_moved", plan.moved) : T("js.settings.wf_saved"))();
      renderPlan(box, plan, (m) => saveWF(false, m).catch(fail), T("js.settings.save_wf"));
    });
  }

  if (ed) {
    Promise.all([api("GET", "/api/meta"), api("GET", "/api/workflows/" + ed.dataset.wf)]).then(([meta, w]) => {
      CATS = meta.categories.map((c) => [c.key, c.label]);
      wf = { statuses: w.statuses.map((s) => Object.assign({}, s)), transitions: new Set(w.transitions.map((t) => t.from + ">" + t.to)) };
      counts = w.counts || {};
      drawStatuses();
    }).catch(fail);

    ed.addEventListener("input", (e) => {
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
    ed.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.dataset.mv) {
        const i = Number(b.closest("tr").dataset.i), j = i + Number(b.dataset.mv);
        if (j < 0 || j >= wf.statuses.length) return;
        [wf.statuses[i], wf.statuses[j]] = [wf.statuses[j], wf.statuses[i]];
        drawStatuses();
      } else if (b.dataset.del !== undefined) {
        const s = wf.statuses.splice(Number(b.dataset.del), 1)[0];
        wf.transitions = new Set([...wf.transitions].filter((p) => !p.split(">").includes(s.key)));
        drawStatuses();
        if (counts[s.key]) say(T("js.settings.status_has_cards", s.label, counts[s.key]));
      } else if (b.dataset.act === "add-status") {
        wf.statuses.push({ key: "", label: "", color: "#868e96", category: "active", isNew: true });
        drawStatuses();
      } else if (b.dataset.act === "preview-wf") {
        saveWF(true).catch(fail);
      } else if (b.dataset.act === "save-wf") {
        // Сначала предпросмотр: если карточкам нужно переехать — показать куда.
        api("PUT", "/api/workflows/" + ed.dataset.wf, Object.assign(collect(), { dry_run: true })).then((plan) => {
          if ((plan.moves || []).some((m) => m.count > 0)) {
            say(T("js.settings.must_move"));
            renderPlan(ed.querySelector("[data-plan]"), plan, (m) => saveWF(false, m).catch(fail), T("js.settings.save_wf"));
          } else return saveWF(false);
        }).catch(fail);
      } else if (b.dataset.act === "delete-wf") {
        if (!confirm(T("js.settings.wf_delete_confirm"))) return;
        api("DELETE", "/api/workflows/" + ed.dataset.wf + "?author=" + encodeURIComponent(OWNER))
          .then(() => { location.href = "/settings"; }).catch(fail);
      }
    });
  }

  // ---------- доска проекта: показывать ли панель Backlog ----------
  for (const box of root.querySelectorAll("input[data-board-backlog]")) {
    const url = "/api/projects/" + encodeURIComponent(box.dataset.boardBacklog) + "/board";
    api("GET", url).then((v) => { box.checked = !!v.show_backlog; }).catch(fail);
    box.addEventListener("change", () => {
      api("PUT", url, { show_backlog: box.checked, author: OWNER })
        .then(() => say(T("js.settings.board_saved"))).catch((e) => { box.checked = !box.checked; fail(e); });
    });
  }

  // ---------- DoR / DoD проекта ----------
  // Черновик живёт в памяти и уходит одним PUT; после сохранения список перечитывается с сервера.
  const clBox = root.querySelector("[data-cl-editors]");
  const clSel = root.querySelector("[data-cl-project]");
  const CL_FIELDS = ["cf_dor", "cf_dod"];
  let clDraft = {};

  // Суффикс случайный: id постоянный ключ отметок, и номер удалённого пункта нельзя отдавать новому.
  const clSlug = (text, taken) => {
    const base = text.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 40) || "item";
    let id;
    do id = base + "-" + Math.random().toString(36).slice(2, 8); while (taken.has(id));
    return id;
  };

  function clDraw() {
    clBox.innerHTML = "";
    for (const key of CL_FIELDS) {
      const c = clDraft[key];
      if (!c) continue;
      const fs = el("fieldset", { class: "cl-set", "data-cl": key });
      const on = el("input", { type: "checkbox", "data-cl-on": "", checked: c.enabled });
      const mode = el("select", { "data-cl-mode": "", "aria-label": T("js.settings.cl_mode") });
      for (const m of ["none", "warn", "block"]) mode.add(new Option(T("js.settings.cl_mode_" + m), m, false, m === c.mode));
      fs.append(el("legend", { text: c.name }),
        el("label", { class: "cl-sw" }, on, " " + T("js.settings.cl_enabled")),
        el("label", {}, T("js.settings.cl_mode") + " ", mode));
      const list = el("ol", { class: "cl-edit" });
      c.items.forEach((it, i) => {
        list.append(el("li", { "data-i": i },
          el("button", { type: "button", "data-cl-mv": "-1", "aria-label": T("js.settings.up"), text: "↑" }),
          el("button", { type: "button", "data-cl-mv": "1", "aria-label": T("js.settings.down"), text: "↓" }),
          el("input", { "data-cl-text": "", value: it.text, maxlength: 200, "aria-label": T("js.settings.cl_item_text") }),
          el("label", { class: "cl-rq" }, el("input", { type: "checkbox", "data-cl-req": "", checked: it.required }), " " + T("js.settings.cl_required")),
          el("button", { type: "button", "data-cl-del": "", class: "danger", "aria-label": T("js.settings.cl_remove"), title: T("js.settings.cl_remove"), text: "×" })));
      });
      fs.append(list, el("button", { type: "button", "data-cl-add": "", text: T("js.settings.cl_add_item") }));
      clBox.append(fs);
    }
    clBox.append(el("div", { class: "wf-actions" }, el("button", { type: "button", "data-cl-save": "", class: "primary", text: T("js.settings.cl_save") })));
  }

  function clLoad() {
    if (!clSel || !clSel.value) return Promise.resolve();
    return api("GET", "/api/projects/" + encodeURIComponent(clSel.value) + "/checklists").then((v) => {
      clDraft = {};
      for (const k of CL_FIELDS) if (v[k]) clDraft[k] = { name: v[k].name, enabled: !!v[k].enabled, mode: v[k].mode || "none", items: (v[k].items || []).map((i) => Object.assign({}, i)) };
      clDraw();
    }).catch(fail);
  }

  if (clSel) {
    const want = new URLSearchParams(location.search).get("cl");
    if (want && [...clSel.options].some((o) => o.value === want)) clSel.value = want;
    clSel.addEventListener("change", () => {
      const q = new URLSearchParams(location.search);
      q.set("cl", clSel.value);
      history.replaceState(null, "", "?" + q.toString());
      clLoad();
    });
    clLoad();

    clBox.addEventListener("input", (e) => {
      const li = e.target.closest("li[data-i]");
      if (!li || !e.target.matches("[data-cl-text]")) return;
      clDraft[li.closest("[data-cl]").dataset.cl].items[Number(li.dataset.i)].text = e.target.value;
    });
    clBox.addEventListener("change", (e) => {
      const fs = e.target.closest("[data-cl]");
      if (!fs) return;
      const c = clDraft[fs.dataset.cl];
      if (e.target.matches("[data-cl-on]")) c.enabled = e.target.checked;
      else if (e.target.matches("[data-cl-mode]")) c.mode = e.target.value;
      else if (e.target.matches("[data-cl-req]")) c.items[Number(e.target.closest("li").dataset.i)].required = e.target.checked;
    });
    clBox.addEventListener("click", (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      if (b.hasAttribute("data-cl-save")) {
        const body = { author: OWNER };
        for (const k of CL_FIELDS) {
          const c = clDraft[k];
          if (!c) continue;
          const taken = new Set(c.items.map((i) => i.id).filter(Boolean));
          body[k] = { enabled: c.enabled, mode: c.mode, items: c.items.map((i) => {
            const id = i.id || clSlug(i.text.trim(), taken);
            taken.add(id);
            return { id, text: i.text.trim(), required: !!i.required };
          }) };
        }
        api("PUT", "/api/projects/" + encodeURIComponent(clSel.value) + "/checklists", body)
          .then(() => { say(T("js.settings.cl_saved")); return clLoad(); }).catch(fail);
        return;
      }
      const fs = b.closest("[data-cl]");
      if (!fs) return;
      const c = clDraft[fs.dataset.cl];
      if (b.hasAttribute("data-cl-add")) {
        c.items.push({ id: "", text: "", required: false });
        clDraw();
        const inputs = clBox.querySelectorAll('[data-cl="' + fs.dataset.cl + '"] [data-cl-text]');
        inputs[inputs.length - 1].focus();
        return;
      }
      const li = b.closest("li[data-i]");
      if (!li) return;
      const i = Number(li.dataset.i);
      if (b.hasAttribute("data-cl-del")) c.items.splice(i, 1);
      else if (b.dataset.clMv) {
        const j = i + Number(b.dataset.clMv);
        if (j < 0 || j >= c.items.length) return;
        [c.items[i], c.items[j]] = [c.items[j], c.items[i]];
      } else return;
      clDraw();
    });
  }

  // ---------- кнопки строк и формы создания ----------
  root.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b || b.closest(".wf-editor")) return;
    const pr = b.closest("tr[data-project]"), lb = b.closest("tr[data-label]");
    const p = pr ? projectAction(b.dataset.act, pr) : lb ? labelAction(b.dataset.act, lb) : null;
    if (p && p.catch) p.catch(fail);
  });

  root.addEventListener("submit", (e) => {
    const f = e.target.closest("form[data-set]");
    if (!f) return;
    e.preventDefault();
    const d = {};
    new FormData(f).forEach((v, k) => { d[k] = String(v).trim(); });
    d.author = OWNER;
    let p;
    if (f.dataset.set === "create-project") {
      d.workflow_id = Number(d.workflow_id);
      p = api("POST", "/api/projects", d).then(done(T("js.settings.project_created")));
    } else if (f.dataset.set === "create-workflow") {
      p = api("POST", "/api/workflows", { name: d.name, copy_from: Number(d.copy_from), author: OWNER })
        .then((w) => { location.href = "/settings?wf=" + w.id; });
    } else if (f.dataset.set === "create-label") {
      p = api("POST", "/api/labels", d).then(done(T("js.settings.label_created")));
    }
    if (p) p.catch(fail);
  });
})();
