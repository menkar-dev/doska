// The code of an extension on its page. On a phone and without this script the files stay plain text.
(() => {
  const root = document.querySelector("[data-code]");
  if (!root || !matchMedia("(min-width: 761px)").matches) return;
  const { api, say, yes, askText } = window.TB;
  const T = (k, ...a) => window.t("js.luaeditor." + k, ...a);
  const $ = (q) => root.querySelector(q);
  const main = root.closest("[data-ext]"), id = main.dataset.ext, canEdit = root.hasAttribute("data-edit");
  let isNew = root.hasAttribute("data-new"), seq = root.dataset.seq;
  const MAIN = "main.lua", MANIFEST = "manifest.json";
  const isTest = (n) => /^tests\//i.test(n);
  const url = (...p) => "/api/v1/extensions" + p.map((x) => "/" + encodeURIComponent(x)).join("");
  const mk = (tag, cls, text) => { const x = document.createElement(tag); if (cls) x.className = cls; if (text != null) x.textContent = text; return x; };
  const lf = (s) => s.replace(/\r\n?/g, "\n");

  const list = $("[data-lua-files]"), host = $("[data-lua-editor]"), state = $("[data-lua-state]"), out = $("[data-lua-out]");
  const save = $("[data-lua-save]"), runBtn = $("[data-lua-run]"), pickVersion = $("[data-lua-version]"), pickCompare = $("[data-lua-compare]");
  const plain = $("[data-lua-plain]");

  let original = new Map([...plain.querySelectorAll("pre[data-name]")].map((p) => [p.dataset.name, lf(p.textContent)]));
  if (!original.size) return; // a package the board cannot read
  let other = null; // the files of the version to compare with
  let CM, view, offers, settings = [], problems = [];
  let current = original.has(MAIN) ? MAIN : [...original.keys()][0];
  const states = new Map(); // by file; the open one is in the view

  plain.hidden = true;
  for (const x of [$(".lua"), $(".lua-pick"), $(".lua-foot"), state, out]) if (x) x.hidden = false;

  const stateOf = (n) => (n === current && view ? view.state : states.get(n));
  const textOf = (n) => stateOf(n).doc.toString();
  const files = () => [...states.keys()].map((n) => ({ name: n, text: textOf(n) }));
  const changed = (n) => { const base = other || original; return !base.has(n) || base.get(n) !== textOf(n); };
  const typed = () => states.size !== original.size || [...states.keys()].some((n) => original.get(n) !== textOf(n));
  const dirty = () => isNew || typed();
  const setState = (n, spec) => { if (n === current) view.dispatch(spec); else states.set(n, states.get(n).update(spec).state); };

  // the first number after the one in the manifest that no version has
  const taken = () => new Set([...document.querySelectorAll("#versions [data-version]")].map((x) => x.dataset.version));
  const VERSION = /("version"\s*:\s*")([^"\\]*)(")/;
  function nextVersion() {
    const m = states.has(MANIFEST) && VERSION.exec(textOf(MANIFEST));
    if (!m) return "";
    const used = taken();
    let v = m[2];
    while (v && used.has(v)) v = /\d/.test(v) ? v.replace(/(\d+)(\D*)$/, (_, n, rest) => Number(n) + 1 + rest) : v + ".1";
    return v;
  }

  function drawFiles() {
    const names = [...new Set([...states.keys(), ...(other ? other.keys() : [])])];
    const rank = (n) => (n === MAIN ? 0 : n === MANIFEST ? 1 : isTest(n) ? 3 : 2);
    names.sort((a, b) => rank(a) - rank(b) || (a < b ? -1 : 1));
    list.replaceChildren(...names.map((n) => {
      const li = mk("li", n === current ? "on" : ""), b = mk("button", "", n), gone = !states.has(n);
      b.type = "button";
      b.dataset.file = n;
      if (n === current) b.setAttribute("aria-current", "true");
      const bad = problems.some((p) => p.file === n);
      const note = bad ? T("file_mistake") : gone ? T("file_gone") : changed(n) ? T("file_changed") : "";
      b.title = note ? n + ": " + note : n;
      if (note) { const dot = mk("i", bad ? "bad" : gone ? "gone" : ""); dot.setAttribute("aria-label", note); dot.setAttribute("role", "img"); b.append(dot); }
      li.append(b);
      if (canEdit && n === current && !gone && n !== MAIN && n !== MANIFEST) {
        const x = mk("button", "x", "×");
        x.type = "button";
        x.dataset.remove = n;
        x.title = T("file_remove", n);
        x.setAttribute("aria-label", x.title);
        li.append(x);
      }
      return li;
    }));
  }
  function drawSave() {
    if (!save) return;
    save.disabled = !view || !dirty();
    const v = nextVersion();
    if (v) save.textContent = T("save_as", v);
  }
  const draw = () => { drawFiles(); drawSave(); };

  // --- the editor
  let compare, access;
  const phrases = () => ({
    Find: T("find"), Replace: T("replace"), next: T("next"), previous: T("previous"), all: T("all"), "match case": T("match_case"), "by word": T("by_word"),
    regexp: T("regexp"), replace: T("replace"), "replace all": T("replace_all"), close: T("close"), "Go to line": T("goto"), go: T("go"),
    Diagnostics: T("mistakes"), "No diagnostics": T("no_problems"), Completions: T("completions"),
  });
  const about = () => ({ inTests: isTest(current), settings });
  function source(ctx) {
    if (!offers || !view.hasFocus) return null;
    const r = window.LuaComplete.complete(offers, ctx.state.doc.toString(), ctx.pos, { ...about(), explicit: ctx.explicit });
    return r && { ...r, validFor: /^[\w-]*$/ };
  }
  const hover = (v, pos) => {
    const x = offers && window.LuaComplete.describe(offers, v.state.doc.toString(), pos, about());
    return x && {
      pos: x.from, end: x.to, above: true,
      create() { const dom = mk("div", "lua-hint"); dom.append(mk("code", "", x.name + ": " + x.type)); if (x.doc) dom.append(mk("p", "", x.doc)); return { dom }; },
    };
  };
  function makeState(name, text) {
    const lua = /\.lua$/.test(name), code = lua || name === MANIFEST;
    return CM.EditorState.create({
      doc: text,
      extensions: [
        CM.lineNumbers(), CM.highlightSpecialChars(), CM.history(), CM.drawSelection(), CM.highlightActiveLine(), CM.highlightActiveLineGutter(),
        CM.EditorState.phrases.of(phrases()), CM.EditorState.tabSize.of(2), CM.indentUnit.of("  "),
        CM.search({ top: true }), CM.highlightSelectionMatches(), CM.syntaxHighlighting(CM.classHighlighter),
        code ? [CM.bracketMatching(), CM.closeBrackets(), CM.indentOnInput(), CM.lintGutter()] : CM.EditorView.lineWrapping,
        lua ? [CM.lua(), CM.autocompletion({ override: [source], icons: false }), CM.hoverTooltip(hover)] : name === MANIFEST ? CM.json() : [],
        CM.keymap.of([
          { key: "Mod-s", preventDefault: true, run: () => { if (save && !save.disabled) save.click(); return true; } },
          { key: "Mod-Enter", run: () => { if (runBtn && !runBtn.disabled) runBtn.click(); return true; } },
          ...CM.closeBracketsKeymap, ...CM.completionKeymap, ...CM.searchKeymap, ...CM.historyKeymap, ...CM.lintKeymap, ...CM.defaultKeymap,
          // Esc, then Tab goes to the next control: CodeMirror sees to that
          { key: "Tab", run: CM.indentMore, shift: CM.indentLess },
        ]),
        CM.EditorView.contentAttributes.of({ "aria-label": T("editor", name), "aria-describedby": "lua-keys", spellcheck: "false" }),
        CM.EditorView.updateListener.of((u) => { if (u.docChanged && !loading) edited(); }),
        access.of([]), compare.of([]),
      ],
    });
  }
  let loading = false;
  function open(name) {
    if (states.has(current) && view) states.set(current, view.state);
    const st = states.get(name);
    current = name;
    loading = true;
    // of the other version only: an empty text, all of it taken away
    view.setState(st || makeState(name, ""));
    const lock = !canEdit || !st;
    view.dispatch({ effects: [
      access.reconfigure(lock ? [CM.EditorState.readOnly.of(true), CM.EditorView.editable.of(false), CM.EditorView.contentAttributes.of({ tabindex: "0" })] : []),
      compare.reconfigure([]),
    ] });
    if (other) {
      view.dispatch({ effects: compare.reconfigure(CM.unifiedMergeView({ original: other.get(name) || "", mergeControls: false, gutter: true, syntaxHighlightDeletions: false })) });
    }
    loading = false;
    underline();
    draw();
  }
  function edited() {
    if (current === MANIFEST) settings = window.LuaComplete.settingsOf(textOf(MANIFEST), settings);
    draw();
    checkSoon();
  }
  function reveal(file, line, column) {
    if (!states.has(file)) return;
    if (file !== current) open(file);
    const l = view.state.doc.line(Math.min(Math.max(line || 1, 1), view.state.doc.lines));
    view.dispatch({ selection: { anchor: Math.min(l.from + place(l.text, column), l.to) }, effects: CM.EditorView.scrollIntoView(l.from, { y: "center" }) });
    view.focus();
  }
  // a column of the server counts bytes
  const place = (text, column) => {
    let i = 0, left = (column || 1) - 1;
    for (const ch of text) {
      if (left <= 0) break;
      left -= new TextEncoder().encode(ch).length;
      i += ch.length;
    }
    return i;
  };

  // --- mistakes
  function underline() {
    const doc = view.state.doc, marks = [];
    for (const p of problems) {
      if (p.file !== current) continue;
      const l = doc.line(Math.min(p.line || 1, doc.lines));
      let from = p.column ? l.from + place(l.text, p.column) : l.from + l.text.search(/\S|$/), to = l.to;
      const word = p.column && /^("[^"]*"|\w+|\S)/.exec(l.text.slice(from - l.from));
      if (word) to = from + word[0].length;
      if (from >= to) from = Math.max(l.from, to - 1);
      marks.push({ from, to, severity: "error", message: p.text });
    }
    view.dispatch(CM.setDiagnostics(view.state, marks));
  }
  function show(text, bad) { state.className = "lua-state" + (bad ? " bad" : ""); state.replaceChildren(text); }
  function showProblems() {
    if (!problems.length) return show(T("no_problems"));
    show("", true);
    for (const p of problems) {
      const at = p.file ? p.file + (p.line ? ":" + p.line : "") : "";
      if (states.has(p.file)) { const b = mk("button", "link", at); b.type = "button"; b.addEventListener("click", () => reveal(p.file, p.line, p.column)); state.append(b, " "); }
      state.append(mk("span", "", p.text), " ");
    }
  }
  let timer = 0, round = 0, checking = false;
  function checkSoon(ms) { round++; clearTimeout(timer); timer = setTimeout(check, ms || 600); }
  async function check() {
    if (!canEdit) return;
    if (checking) return checkSoon(300);
    const mine = round;
    checking = true;
    try {
      const r = await api("POST", url("check"), { files: files() });
      if (mine === round) { problems = r.problems; showProblems(); underline(); drawFiles(); }
    } catch (e) {
      if (e.status === 429 || e.status === 409) checkSoon(1500);
      else if (mine === round) { problems = []; underline(); show(T("not_checked", e.message), true); }
    }
    checking = false;
  }

  // --- tests
  async function run() {
    runBtn.disabled = true;
    checkSoon(1);
    out.replaceChildren(mk("p", "muted", T("tests_running")));
    try {
      const r = await api("POST", url("test"), { files: files() });
      const rows = [];
      if (r.problem) {
        const p = mk("p", "bad");
        if (states.has(r.problem.file)) { const b = mk("button", "link", r.problem.file + (r.problem.line ? ":" + r.problem.line : "")); b.type = "button"; b.addEventListener("click", () => reveal(r.problem.file, r.problem.line, r.problem.column)); p.append(b, " "); }
        p.append(r.problem.text);
        rows.push(p);
      } else {
        const stopped = r.cases.length < r.total;
        rows.push(mk("p", r.passed === r.total ? "ok" : "bad", T("tests_passed", r.passed, r.total) + (stopped ? " · " + T("tests_stopped") : "")));
        const ul = mk("ul");
        for (const c of [...r.cases].sort((a, b) => a.passed - b.passed)) {
          const li = mk("li", c.passed ? "pass" : "fail"), b = mk("button", "link", c.name);
          b.type = "button";
          b.title = c.file + ":" + c.line;
          b.addEventListener("click", () => reveal(c.file, c.line));
          li.append(mk("i", "", c.passed ? "✓" : "✗"), b);
          const said = (k, t) => k + (t ? " “" + t + "”" : "");
          if (!c.passed) li.append(mk("span", "ext-meta", T("want_got", said(c.want, c.want_text), said(c.got, c.text))));
          if (c.printed) li.append(mk("pre", "", c.printed));
          ul.append(li);
        }
        rows.push(ul);
      }
      out.replaceChildren(...rows);
      out.scrollTop = 0;
    } catch (e) { out.replaceChildren(mk("p", "bad", e.message)); }
    runBtn.disabled = false;
  }

  // --- versions
  const mapOf = (r) => new Map(r.files.map((f) => [f.name, lf(f.text)]));
  const load = async (s) => {
    const r = await api("GET", url(id, "versions", s));
    if (r.unreadable) throw new Error(r.unreadable);
    return mapOf(r);
  };
  function fill(map) {
    original = map;
    states.clear();
    for (const [n, text] of map) states.set(n, makeState(n, text));
    settings = window.LuaComplete.settingsOf(map.get(MANIFEST) || "", []);
    problems = [];
  }
  async function saveVersion() {
    const v = nextVersion();
    save.disabled = true;
    try {
      const m = states.has(MANIFEST) && VERSION.exec(textOf(MANIFEST));
      if (m && v !== m[2]) setState(MANIFEST, { changes: { from: m.index + m[1].length, to: m.index + m[1].length + m[2].length, insert: v } });
      const sent = files();
      const r = await api("POST", url(id, "versions"), { files: sent, new: isNew });
      if (isNew) {
        isNew = false;
        original = new Map(sent.map((f) => [f.name, f.text]));
        location.href = "/settings/extensions/" + encodeURIComponent(id) + "#code";
        return;
      }
      original = new Map(sent.map((f) => [f.name, f.text]));
      seq = String(r.seq);
      say(T("saved", r.version));
      await readPage();
    } catch (e) {
      say(e.message, true);
      // somebody has saved this number: the list knows the next free one
      if (e.status === 409 && !isNew) await readPage().catch(() => {});
    }
    draw();
  }
  // the list of versions as the server draws it; the editor keeps its cursor and its history
  async function readPage() {
    const r = await fetch("/settings/extensions/" + encodeURIComponent(id) + "?version=" + seq);
    if (!r.ok) return;
    const page = new DOMParser().parseFromString(await r.text(), "text/html");
    for (const q of ["#versions", "[data-ext-head]"]) {
      const fresh = page.querySelector(q), old = document.querySelector(q);
      if (fresh && old) old.replaceWith(fresh);
    }
    const with_ = pickCompare.value;
    pickVersion.replaceChildren(...page.querySelector("[data-lua-version]").options);
    pickCompare.replaceChildren(...page.querySelector("[data-lua-compare]").options);
    pickVersion.value = seq;
    pickCompare.value = with_;
  }

  list.addEventListener("click", (e) => {
    const b = e.target.closest("button");
    if (!b || !view) return;
    if (b.dataset.file) { open(b.dataset.file); view.focus(); return; }
    const n = b.dataset.remove, next = states.has(MAIN) ? MAIN : [...states.keys()].find((x) => x !== n);
    open(next);
    states.delete(n);
    problems = problems.filter((p) => p.file !== n);
    edited();
  });
  const add = $("[data-lua-add]");
  if (add) {
    add.addEventListener("click", async () => {
      if (!view) return;
      const n = ((await askText(T("file_name"), "tests/")) || "").trim();
      if (!n) return;
      if (!/^([\w-]+\/)?[\w-][\w.-]*\.lua$|^README\.md$|^LICENSE$/.test(n)) return say(T("file_bad"), true);
      if ([...states.keys()].some((x) => x.toLowerCase() === n.toLowerCase())) return say(T("file_taken"), true);
      states.set(n, makeState(n, ""));
      open(n);
      edited();
      view.focus();
    });
  }
  if (save) save.addEventListener("click", saveVersion);
  if (runBtn) runBtn.addEventListener("click", run);
  if (pickVersion) {
    pickVersion.addEventListener("change", async () => {
      const to = pickVersion.value;
      if (dirty() && !(await yes(T("discard"), { danger: true }))) { pickVersion.value = seq; return; }
      try {
        const map = await load(to);
        const keep = map.has(current) ? current : MAIN;
        seq = to;
        fill(map);
        current = "";
        open(keep);
        checkSoon(1);
      } catch (e) { pickVersion.value = seq; say(e.message, true); }
    });
    pickCompare.addEventListener("change", async () => {
      try { other = pickCompare.value ? await load(pickCompare.value) : null; } catch (e) { other = null; pickCompare.value = ""; say(e.message, true); }
      open(states.has(current) || (other && other.has(current)) ? current : MAIN);
    });
  }
  window.addEventListener("beforeunload", (e) => { if (view && typed()) e.preventDefault(); });

  drawFilesFirst();
  function drawFilesFirst() {
    list.replaceChildren(...[...original.keys()].map((n) => { const li = mk("li", n === current ? "on" : ""), b = mk("button", "", n); b.type = "button"; b.dataset.file = n; li.append(b); return li; }));
    if (out) out.replaceChildren(mk("p", "muted", T("tests_idle")));
    if (state) show(T("checking"));
  }
  const script = mk("script");
  script.src = root.dataset.editor;
  script.addEventListener("error", () => { plain.hidden = false; for (const x of [$(".lua"), $(".lua-pick"), $(".lua-foot"), state, out]) if (x) x.hidden = true; });
  script.addEventListener("load", () => {
    CM = window.CodeMirror;
    compare = new CM.Compartment();
    access = new CM.Compartment();
    fill(original);
    view = new CM.EditorView({ parent: host });
    const first = current;
    current = "";
    open(first);
    root.dataset.ready = "1";
    window.LuaEditor = {
      files,
      // a new file next to the others, open
      add(folder, name, text) {
        let n = folder + name + ".lua";
        for (let i = 2; [...states.keys()].some((x) => x.toLowerCase() === n.toLowerCase()); i++) n = folder + name + "-" + i + ".lua";
        states.set(n, makeState(n, text));
        open(n);
        edited();
        view.focus();
        return n;
      },
    };
    check();
  });
  document.head.append(script);
  api("GET", "/api/v1/extension-api").then((r) => { offers = r; }).catch((e) => say(e.message, true));
})();
