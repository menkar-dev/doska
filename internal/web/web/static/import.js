// Импорт из CSV (/settings/import). Файл держит страница и шлёт его заново на каждый запрос: сервер ничего не
// хранит. Всё из файла выводится только через textContent.
(function () {
  "use strict";
  const T = window.t, Tn = window.tn;
  const root = document.querySelector("[data-import]");
  if (!root) return;
  const $ = (s) => root.querySelector(s);
  const steps = [1, 2, 3, 4].map((n) => $(`[data-step="${n}"]`));
  const next = $('[data-act="next"]'), back = $('[data-act="back"]'), cancel = $('[data-act="cancel"]');
  const errBox = $("[data-error]"), state = $("[data-state]");

  let step = 1, file = null, info = null, preview = null, result = null, busy = false, seq = 0;
  // Решения человека переживают повторный разбор: ключ — значение файла.
  let chosen = { statuses: {}, types: {}, priorities: {}, estimates: {}, people: {}, link_types: {} };
  let columns = null, dateFormat = "", createLabels = true, textFormat = "", sprintLabel = false;
  const MANY = ["labels", "parent", "comment", "link", "version", "sprint", "attachment"];
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  let timeZone = zone;

  const el = (tag, attrs, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (k === "text") n.textContent = v;
      else if (v !== false && v != null) n.setAttribute(k, v === true ? "" : v);
    }
    kids.forEach((k) => k != null && n.append(k));
    return n;
  };
  const select = (attrs, options, value) => {
    const s = el("select", attrs, ...options.map(([v, l]) => el("option", { value: v, text: l })));
    s.value = value;
    return s;
  };
  const field = (name) => $(`[name="${name}"]`);
  const isNew = () => $('[name="target"]:checked').value === "new";

  function showError(msg) {
    errBox.textContent = msg || "";
    errBox.hidden = !msg;
  }

  function options() {
    const target = isNew()
      ? { new: true, key: field("key").value.trim(), name: field("name").value.trim(), prefix: field("prefix").value.trim(), workflow_id: Number(field("workflow").value) }
      : { new: false, key: field("project").value };
    return Object.assign({
      delimiter: field("delimiter").value, encoding: field("encoding").value, columns,
      date_format: dateFormat, time_zone: timeZone, target,
      keep_numbers: field("keep").checked, create_labels: createLabels,
      fingerprint: preview ? preview.fingerprint : "", text_format: textFormat, sprint_label: sprintLabel,
    }, chosen);
  }

  async function send(url) {
    const body = new FormData();
    body.append("options", new Blob([JSON.stringify(options())], { type: "application/json" }), "options.json");
    body.append("file", file, "import.csv");
    const r = await TBErr.fetch(url, { method: "POST", headers: { "X-Doska-Import": "1" }, body });
    if (r.status === 401) throw TBErr.signedOut();
    const data = await r.json().catch(() => ({}));
    if (!r.ok) {
      const err = new Error(TBErr.text(r, data));
      err.status = r.status;
      throw err;
    }
    return data;
  }

  // Разбор файла; ответ на устаревший запрос отбрасывается.
  async function analyze() {
    if (!file) return;
    const mine = ++seq;
    setBusy(T("js.import.reading"));
    try {
      const data = await send("/api/v1/imports/analyze");
      if (mine !== seq) return;
      info = data;
      showError("");
    } catch (e) {
      if (mine !== seq) return;
      info = null;
      showError(e.message);
    }
    setBusy("");
    render();
  }

  function setBusy(msg) {
    busy = !!msg;
    state.textContent = msg;
    footer();
  }

  // Ключ из названия выходит только латиницей: без неё его вводит человек.
  function keyHint() {
    const why = $("[data-key-why]");
    why.textContent = isNew() && field("name").value.trim() && !field("key").value.trim() ? T("js.import.need_key") : "";
  }

  // Шаг сменился: фокус на нём, иначе он упал бы на начало страницы.
  function focusStep() {
    steps[step - 1].focus();
  }

  const targetReady = () => (isNew() ? field("key").value.trim() !== "" : field("project").value !== "");

  // Что мешает предпросмотру: пустая строка — ничего.
  function unresolved() {
    if (!info) return "-";
    if (!info.columns.some((c) => c.field === "title")) return T("js.import.need_title");
    if (info.dates.total > 0 && !info.dates.format) return T("js.import.need_date");
    const open = info.statuses.filter((v) => !(chosen.statuses[v.value] || v.suggest)).length;
    return open ? Tn("js.import.need_status", open) : "";
  }

  function footer() {
    keyHint();
    back.hidden = step === 1 || step === 4;
    cancel.hidden = step === 4;
    next.hidden = step === 4;
    let label = T("js.import.next"), off = busy;
    if (step === 1) off = off || !info || !targetReady();
    if (step === 2) {
      label = T("js.import.preview");
      off = off || !!unresolved();
    }
    if (step === 3) {
      const n = preview ? preview.create : 0;
      label = n ? Tn("js.import.run", n) : T("js.import.nothing");
      off = off || !n;
    }
    next.textContent = label;
    next.disabled = off;
    back.disabled = busy;
    cancel.disabled = busy;
    root.querySelectorAll("[data-mark]").forEach((li) => {
      if (Number(li.dataset.mark) === step) li.setAttribute("aria-current", "step");
      else li.removeAttribute("aria-current");
    });
    steps.forEach((s, i) => { s.hidden = i !== step - 1; });
  }

  function renderFile() {
    const rec = $("[data-recognised]"), change = $("[data-change]");
    change.hidden = !file;
    rec.hidden = !info;
    const why = $("[data-keep-why]");
    why.textContent = "";
    if (!info) return;
    const delim = info.delimiter === "\t" ? T("js.import.tab") : info.delimiter === "," ? T("js.import.comma") : info.delimiter;
    rec.textContent = T("js.import.recognised", info.source === "jira" ? "Jira" : "CSV", Tn("js.import.issues", info.issues), delim, info.encoding.toUpperCase());
    const prefix = field("prefix");
    if (isNew() && !prefix.value && info.file_prefix && !info.prefix_taken) prefix.placeholder = info.file_prefix;
    const keep = field("keep");
    keep.disabled = !info.keep_possible;
    why.textContent = info.keep_possible ? "" : info.keep_why;
  }

  function mapping(title, list, optionsList, map, empty, mark) {
    if (!list.length) return null;
    const rows = list.map((v, i) => {
      const current = v.value in map ? map[v.value] : v.suggest;
      const opts = optionsList.map((o) => [o.value, o.label]);
      if (empty !== null) opts.unshift(["", empty]);
      const s = select({ "aria-label": v.value, "data-map": title, "data-i": i }, opts, current);
      s.addEventListener("change", () => {
        map[v.value] = s.value;
        preview = null;
        if (mark) flag.hidden = !!s.value;
        footer();
        hint();
      });
      const flag = el("span", { class: "im-flag", title: T("js.import.choose"), text: "!" });
      flag.hidden = !mark || !!current;
      return el("tr", {}, el("th", { scope: "row", text: v.value === "" ? T("js.import.empty") : v.value }),
        el("td", { class: "muted", text: String(v.count) }), el("td", {}, s, flag));
    });
    return el("section", {}, el("h3", { text: title }), el("table", { class: "set-table im-map" }, el("tbody", {}, ...rows)));
  }

  let hint = () => {};

  function renderMapping() {
    const box = steps[1];
    const keepFocus = document.activeElement && box.contains(document.activeElement) ? document.activeElement.name : "";
    box.textContent = "";
    if (!info) return;
    const fieldOptions = [["", T("js.import.f_none")], ...info.fields.map((f) => [f, T("js.import.f_" + f)])];
    const empty = [];
    const cols = info.columns.map((c, i) => {
      const s = select({ name: "col" + i, "aria-label": T("js.import.col_aria", c.name) }, fieldOptions, c.field);
      s.addEventListener("change", () => {
        columns = info.columns.map((x) => x.field);
        // Остальные поля берутся из одной колонки.
        if (s.value && !MANY.includes(s.value)) columns = columns.map((f) => (f === s.value ? "" : f));
        columns[i] = s.value;
        preview = null;
        analyze();
      });
      const row = el("tr", {}, el("th", { scope: "row", text: c.name }),
        el("td", { class: "muted small", text: c.samples.join(" · ") }), el("td", {}, s));
      if (c.samples.length || c.field) return row;
      empty.push(row);
      return null;
    }).filter(Boolean);
    box.append(el("h3", { text: T("js.import.columns") }), el("div", { class: "im-scroll" },
      el("table", { class: "set-table im-map" }, el("tbody", {}, ...cols))));
    if (empty.length) box.append(el("details", {}, el("summary", { text: Tn("js.import.empty_columns", empty.length) }),
      el("div", { class: "im-scroll" }, el("table", { class: "set-table im-map" }, el("tbody", {}, ...empty)))));

    const text = select({ name: "textformat" }, [["jira", T("js.import.text_jira")], ["plain", T("js.import.text_plain")]], info.text_format);
    text.addEventListener("change", () => { textFormat = text.value; preview = null; });
    box.append(el("p", { class: "im-row" }, el("label", {}, T("js.import.text_format") + " ", text)));

    const d = info.dates;
    if (d.total > 0) {
      const fmt = select({ name: "dateformat" }, [["", T("js.import.date_pick")], ...d.formats.map((f) => [f, f])], d.format);
      fmt.addEventListener("change", () => { dateFormat = fmt.value; preview = null; analyze(); });
      const zones = (Intl.supportedValuesOf ? Intl.supportedValuesOf("timeZone") : []).slice();
      for (const z of ["UTC", zone]) if (!zones.includes(z)) zones.unshift(z);
      const tz = select({ name: "timezone" }, zones.map((z) => [z, z]), timeZone);
      tz.addEventListener("change", () => { timeZone = tz.value; preview = null; });
      let example = "";
      if (d.example_as) {
        const day = new Date(d.example_as + "T00:00:00Z").toLocaleDateString(document.documentElement.lang || "en", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });
        example = "“" + d.example + "” = " + day;
      } else if (d.format) example = T("js.import.date_unread", d.example);
      else if (!d.candidates || !d.candidates.length) example = T("js.import.date_mixed", d.example);
      else example = T("js.import.date_ambiguous", d.example, d.candidates.join(", "));
      box.append(el("h3", { text: T("js.import.dates") }), el("p", { class: "im-row" },
        el("label", {}, T("js.import.format") + " ", fmt), el("label", {}, T("js.import.zone") + " ", tz),
        el("span", { class: d.format ? "muted" : "im-flag-text", text: example })));
    }

    [
      mapping(T("js.import.statuses"), info.statuses, info.status_options, chosen.statuses, T("js.import.choose"), true),
      mapping(T("js.import.types"), info.types, info.type_options, chosen.types, null),
      mapping(T("js.import.priorities"), info.priorities, ["P0", "P1", "P2", "P3"].map((p) => ({ value: p, label: p })), chosen.priorities, null),
      mapping(T("js.import.estimates"), info.estimates, info.point_options, chosen.estimates, T("js.import.no_estimate")),
      mapping(T("js.import.people"), info.people, info.person_options, chosen.people, T("js.import.nobody")),
      mapping(T("js.import.link_types"), info.link_types.map((v) => ({ value: v.value, count: v.count, suggest: "relates_to" })),
        [{ value: "relates_to", label: T("js.import.link_relates") }, { value: "skip", label: T("js.import.link_skip") }], chosen.link_types, null),
    ].forEach((s) => s && box.append(s));

    if (info.has_sprints) {
      const cb = el("input", { type: "checkbox", name: "sprintlabel" });
      cb.checked = sprintLabel;
      cb.addEventListener("change", () => { sprintLabel = cb.checked; preview = null; analyze(); });
      box.append(el("h3", { text: T("js.import.sprints") }), el("label", {}, cb, " " + T("js.import.sprint_label")));
    }
    if (info.new_labels > 0) {
      const cb = el("input", { type: "checkbox", name: "labels" });
      cb.checked = createLabels;
      cb.addEventListener("change", () => { createLabels = cb.checked; preview = null; });
      box.append(el("h3", { text: T("js.import.labels") }), el("label", {}, cb, " " + Tn("js.import.create_labels", info.new_labels)));
    }
    const note = el("p", { class: "im-flag-text", "aria-live": "polite" });
    box.append(note);
    hint = () => { note.textContent = unresolved(); };
    hint();
    if (keepFocus) { const f = box.querySelector(`[name="${keepFocus}"]`); if (f) f.focus(); }
  }

  function notes(list) {
    return list.map((n) => {
      const rows = n.rows.slice(0, 50).map((r) => el("li", { text: [T("js.import.row", r.row), r.key, r.detail].filter(Boolean).join(" · ") }));
      if (n.rows.length > rows.length) rows.push(el("li", { class: "muted", text: T("js.import.more", n.rows.length - rows.length) }));
      return el("details", {}, el("summary", { text: n.title + " (" + n.count + ")" }), el("ul", {}, ...rows));
    });
  }

  function download(csv) {
    const a = el("a", { download: "import-report.csv" });
    a.href = URL.createObjectURL(new Blob(["\ufeff" + csv], { type: "text/csv;charset=utf-8" }));
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  function downloadButton(csv) {
    const b = el("button", { type: "button", text: T("js.import.download") });
    b.addEventListener("click", () => download(csv));
    return b;
  }

  const extras = (p) => el("p", { "data-extras": true, text: T("js.import.extras", p.comments, p.links, p.versions, p.new_versions, p.attachments) });

  function renderPreview() {
    const box = steps[2];
    box.textContent = "";
    if (!preview) return;
    const p = preview;
    box.append(el("p", {}, el("strong", { text: T("js.import.counts", p.create, p.skip, p.fail) })));
    box.append(extras(p));
    if (!p.create) box.append(el("p", { class: "im-flag-text", text: T("js.import.nothing_long") }));
    (p.hints || []).forEach((h) => box.append(el("p", { class: "muted", text: h })));
    if (p.notes.length) box.append(el("h3", { text: T("js.import.warnings", p.warnings) }), ...notes(p.notes), el("p", {}, downloadButton(p.list_csv)));
    if (p.first.length) {
      const head = ["th_key", "th_type", "th_title", "th_status", "th_priority", "th_estimate", "th_assignee"].map((k) => el("th", { scope: "col", text: T("js.import." + k) }));
      const rows = p.first.map((x) => el("tr", {}, ...[x.key, x.type, x.title, x.status, x.priority, x.estimate == null ? "" : String(x.estimate), x.assignee].map((v) => el("td", { text: v }))));
      box.append(el("h3", { text: Tn("js.import.first", p.first.length) }), el("div", { class: "im-scroll" },
        el("table", { class: "set-table" }, el("thead", {}, el("tr", {}, ...head)), el("tbody", {}, ...rows))));
    }
  }

  function renderResult() {
    const box = steps[3];
    box.textContent = "";
    const r = result;
    box.append(el("p", { tabindex: "-1", "data-done": true }, el("strong", { text: T("js.import.result", r.imported, r.skipped, r.failed) })), extras(r));
    if (r.notes.length) box.append(el("h3", { text: T("js.import.not_carried") }), ...notes(r.notes), el("p", {}, downloadButton(r.list_csv)));
    box.append(el("p", {}, el("a", { href: "/backlog?project=" + encodeURIComponent(r.project), text: T("js.import.open") })));
    box.querySelector("[data-done]").focus();
  }

  function render() {
    renderFile();
    if (step === 2) renderMapping();
    footer();
  }

  function pick(f) {
    if (!f) return;
    file = f;
    info = preview = null;
    columns = null;
    dateFormat = textFormat = "";
    sprintLabel = false;
    chosen = { statuses: {}, types: {}, priorities: {}, estimates: {}, people: {}, link_types: {} };
    step = 1;
    if (f.size > 20 * 1024 * 1024) {
      file = null;
      showError(T("js.import.too_big"));
      render();
      return;
    }
    analyze();
  }

  field("file").addEventListener("change", (e) => pick(e.target.files[0]));
  const drop = $("[data-drop]");
  ["dragenter", "dragover"].forEach((n) => drop.addEventListener(n, (e) => { e.preventDefault(); drop.classList.add("over"); }));
  ["dragleave", "drop"].forEach((n) => drop.addEventListener(n, (e) => { e.preventDefault(); drop.classList.remove("over"); }));
  drop.addEventListener("drop", (e) => pick(e.dataTransfer.files[0]));

  // Разбор заново: другой разделитель или кодировка — другие колонки, другой проект — другие статусы и номера.
  ["delimiter", "encoding"].forEach((n) => field(n).addEventListener("change", () => { columns = null; dateFormat = ""; preview = null; analyze(); }));
  root.querySelectorAll('[name="target"]').forEach((r) => r.addEventListener("change", () => {
    $("[data-new-fields]").hidden = !isNew();
    $("[data-existing-fields]").hidden = isNew();
    chosen.statuses = {};
    preview = null;
    footer();
    analyze();
  }));
  ["project", "workflow", "prefix"].forEach((n) => field(n).addEventListener("change", () => {
    if (n !== "prefix") chosen.statuses = {};
    preview = null;
    analyze();
  }));
  field("key").addEventListener("input", () => { preview = null; footer(); });
  field("name").addEventListener("input", () => {
    const key = field("key");
    if (!key.dataset.own) key.value = field("name").value.toLowerCase().replace(/[^a-z0-9._-]+/g, "-").replace(/^[^a-z0-9]+|-+$/g, "").slice(0, 60);
    preview = null;
    footer();
  });
  field("key").addEventListener("change", () => { field("key").dataset.own = field("key").value ? "1" : ""; });

  cancel.addEventListener("click", () => { location.href = "/settings/workspace"; });
  back.addEventListener("click", () => {
    showError("");
    step -= 1;
    render();
    focusStep();
  });
  next.addEventListener("click", async () => {
    showError("");
    if (step === 1) {
      step = 2;
      render();
      focusStep();
      return;
    }
    const running = step === 3;
    setBusy(T(running ? "js.import.running" : "js.import.planning"));
    try {
      if (running) {
        result = await send("/api/v1/imports");
        step = 4;
        setBusy("");
        renderResult();
      } else {
        preview = null;
        preview = await send("/api/v1/imports/preview");
        step = 3;
        setBusy("");
        renderPreview();
        footer();
        focusStep();
      }
    } catch (e) {
      setBusy("");
      showError(e.message);
      // Доска изменилась: прежний предпросмотр не годится, его надо построить заново.
      if (running && e.status === 409) {
        preview = null;
        step = 2;
        footer();
        focusStep();
        analyze();
      }
    }
    footer();
  });

  footer();
})();
