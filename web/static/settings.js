// «Проекты и процессы»: проекты, редактор процесса с матрицей переходов,
// предпросмотр и применение переезда карточек, метки. Всё через REST /api;
// после изменения страница перечитывается целиком.
(function () {
  "use strict";
  const root = document.querySelector("[data-settings]");
  if (!root) return;
  const OWNER = document.body.dataset.owner || "владелец";
  const toast = document.getElementById("toast");
  const CATS = [["backlog", "Бэклог"], ["active", "В работе"], ["waiting", "Ожидание"], ["done", "Готово"], ["cancelled", "Отменено"]];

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
      throw new Error("нужен вход");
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
        el("th", { text: "Статус сейчас" }), el("th", { text: "Карточек" }), el("th", { text: "Куда" }))));
      const tb = el("tbody");
      for (const m of moves) {
        const sel = el("select", { "data-from": m.from });
        for (const o of m.options) sel.add(new Option(o.label + " (" + o.key + ")", o.key, false, o.key === m.to));
        tb.append(el("tr", {}, el("td", { text: m.from_label }), el("td", { text: String(m.count) }), el("td", {}, sel)));
      }
      t.append(tb);
      box.append(el("p", { class: "small", text: "Карточки поедут так (по умолчанию — по категории; поменяйте, если нужно). Каждая получит событие в журнал." }), t);
    } else {
      box.append(el("p", { class: "small muted", text: "Карточки никуда не переезжают." }));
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
            .then((p) => done("Процесс проекта сменён, карточек переехало: " + p.moved)()).catch(fail);
        }, "Сменить процесс проекта");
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
        if (!confirm("Ключи задач проекта станут " + body.prefix + "-…; прежние ключи продолжат находить задачи. Сменить префикс?")) return;
      }
      if (!("name" in body) && !("color" in body) && !("prefix" in body)) return say("Нечего сохранять");
      return api("PATCH", url, body).then(done("Проект сохранён"));
    }
    if (act === "archive") {
      try {
        return await api("POST", url + "/archive", { author: OWNER }).then(done("Проект в архиве"));
      } catch (e) {
        if (!(e.data && e.data.confirm_required)) throw e;
        const list = (e.data.tasks || []).map((t) => "#" + t.id + " " + t.title + " — " + (t.status_label || t.status)).join("\n");
        if (!confirm("В проекте открытые задачи (" + e.data.count + "). Их статусы не изменятся, но задачи станут только для чтения:\n\n" + list + "\n\nОтправить проект в архив?")) return;
        return api("POST", url + "/archive", { author: OWNER, confirm: true }).then(done("Проект в архиве"));
      }
    }
    if (act === "unarchive") return api("POST", url + "/unarchive", { author: OWNER }).then(done("Проект возвращён"));
    if (act === "delete-project") {
      const total = Number(tr.dataset.total);
      let q = "?author=" + encodeURIComponent(OWNER);
      if (total > 0) {
        const typed = prompt("В проекте задач: " + total + ". Они будут удалены вместе с журналами (перед этим — резервная копия базы). " +
          "Чтобы подтвердить, введите число задач:");
        if (typed === null) return;
        q += "&delete_tasks=" + encodeURIComponent(typed.trim());
      } else if (!confirm("Удалить пустой проект «" + key + "»?")) return;
      return api("DELETE", url + q).then(done("Проект удалён"));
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
      if (Object.keys(body).length === 1) return say("Нечего сохранять");
      return api("PATCH", url, body).then(done("Метка сохранена"));
    }
    if (act === "merge-label") {
      const into = tr.querySelector("[name=into]").value;
      if (!into) return say("Выберите, с какой меткой слить", true);
      if (!confirm("Слить «" + key + "» в «" + into + "»? На задачах (" + tr.dataset.usage + ") «" + key + "» заменится на «" + into + "», метка «" + key + "» исчезнет.")) return;
      return api("POST", url + "/merge", { into, author: OWNER }).then((l) => done(l.skipped_archived
        ? "Слиты; на задачах архивных проектов (" + l.skipped_archived + ") «" + key + "» осталась" : "Метки слиты")());
    }
    if (act === "delete-label") {
      const n = Number(tr.dataset.usage);
      if (!confirm(n ? "Метку «" + key + "» потеряют задачи: " + n + ". Удалить?" : "Удалить метку «" + key + "»?")) return;
      return api("DELETE", url + "?confirm=" + n + "&author=" + encodeURIComponent(OWNER)).then((r) => done(r.skipped_archived
        ? "Снята с живых задач; на задачах архивных проектов (" + r.skipped_archived + ") осталась" : "Метка удалена")());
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
      const cat = el("select", { "data-f": "category", "aria-label": "Категория" });
      CATS.forEach(([k, l]) => cat.add(new Option(l, k, false, k === s.category)));
      const n = counts[s.key] || 0;
      tb.append(el("tr", { "data-i": i },
        el("td", {}, el("button", { type: "button", "data-mv": "-1", "aria-label": "Выше", text: "↑" }),
          el("button", { type: "button", "data-mv": "1", "aria-label": "Ниже", text: "↓" })),
        el("td", {}, s.isNew ? el("input", { "data-f": "key", value: s.key, size: 14, placeholder: "ключ", "aria-label": "Ключ" }) : el("code", { text: s.key })),
        el("td", {}, el("input", { "data-f": "label", value: s.label, maxlength: 40, "aria-label": "Подпись" })),
        el("td", {}, el("input", { type: "color", "data-f": "color", value: s.color || "#868e96", "aria-label": "Цвет" })),
        el("td", {}, cat),
        el("td", {}, el("input", { type: "checkbox", "data-f": "waits_owner", checked: !!s.waits_owner, disabled: s.category !== "waiting",
          "aria-label": "Ждёт владельца", title: "Задача в этом статусе ждёт владельца (дашборд «Ждут меня»); только категория «Ждёт»" }),
          el("input", { type: "checkbox", "data-f": "queue", checked: !!s.queue, disabled: s.category !== "active",
          "aria-label": "Queue", title: "Queue: taken but not started (To Do), not counted as in progress; category active only" })),
        el("td", {}, el("input", { "data-f": "wip", value: s.wip == null ? "" : s.wip, size: 3, inputmode: "numeric", placeholder: "—", "aria-label": "WIP-лимит" })),
        el("td", { text: String(n) }),
        el("td", {}, el("button", { type: "button", "data-del": i, class: "danger", text: "×", title: n ? "В статусе карточки — при сохранении спросим, куда их" : "Удалить статус" }))));
    });
    drawMatrix();
  }

  function drawMatrix() {
    const box = ed.querySelector("[data-matrix]");
    box.innerHTML = "";
    const t = el("table", { class: "matrix" });
    const head = el("tr", {}, el("th", { text: "из \\ в" }));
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
    box.append(t, el("p", { class: "small muted", text: wf.transitions.size ? "Переходов: " + wf.transitions.size : "Переходы свободные." }));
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
      if (!dry) return done("Процесс сохранён" + (plan.moved ? ", карточек переехало: " + plan.moved : ""))();
      renderPlan(box, plan, (m) => saveWF(false, m).catch(fail), "Сохранить процесс");
    });
  }

  if (ed) {
    api("GET", "/api/workflows/" + ed.dataset.wf).then((w) => {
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
        if (counts[s.key]) say("В статусе «" + s.label + "» карточек: " + counts[s.key] + " — при сохранении выберите, куда их");
      } else if (b.dataset.act === "add-status") {
        wf.statuses.push({ key: "", label: "", color: "#868e96", category: "active", isNew: true });
        drawStatuses();
      } else if (b.dataset.act === "preview-wf") {
        saveWF(true).catch(fail);
      } else if (b.dataset.act === "save-wf") {
        // Сначала предпросмотр: если карточкам нужно переехать — показать куда.
        api("PUT", "/api/workflows/" + ed.dataset.wf, Object.assign(collect(), { dry_run: true })).then((plan) => {
          if ((plan.moves || []).some((m) => m.count > 0)) {
            say("Карточкам нужно переехать — проверьте, куда, и подтвердите");
            renderPlan(ed.querySelector("[data-plan]"), plan, (m) => saveWF(false, m).catch(fail), "Сохранить процесс");
          } else return saveWF(false);
        }).catch(fail);
      } else if (b.dataset.act === "delete-wf") {
        if (!confirm("Удалить процесс? Только если ни один проект его не использует.")) return;
        api("DELETE", "/api/workflows/" + ed.dataset.wf + "?author=" + encodeURIComponent(OWNER))
          .then(() => { location.href = "/settings"; }).catch(fail);
      }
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
      p = api("POST", "/api/projects", d).then(done("Проект создан"));
    } else if (f.dataset.set === "create-workflow") {
      p = api("POST", "/api/workflows", { name: d.name, copy_from: Number(d.copy_from), author: OWNER })
        .then((w) => { location.href = "/settings?wf=" + w.id; });
    } else if (f.dataset.set === "create-label") {
      p = api("POST", "/api/labels", d).then(done("Метка создана"));
    }
    if (p) p.catch(fail);
  });
})();
