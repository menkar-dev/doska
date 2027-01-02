// The server counts positions in runes, the DOM in UTF-16. An outdated request is aborted, its answer dropped.
(function () {
  "use strict";
  const T = window.t;
  const DEBOUNCE_MS = 150;
  let seqId = 0;

  const toRunes = (s, u) => Array.from(s.slice(0, u)).length;
  const toUnits = (s, n) => Array.from(s).slice(0, n).join("").length;

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  const CHECK_MS = 1500;
  const boxes = new WeakMap(); // field -> error message and colours
  let shownBox = null;         // one per page
  let forced = null;           // the field taken by Enter or a variant: check it even if unchanged

  async function askServer(q, pos, signal) {
    const r = await TBErr.fetch("/api/v1/jql/suggest?q=" + encodeURIComponent(q) + "&pos=" + pos, { signal, headers: { Accept: "application/json" } });
    if (!r.ok) { const x = new Error(String(r.status)); x.status = r.status; throw x; }
    return r.json();
  }

  // the word at the error, in characters
  function wordAt(rs, pos) {
    const i = Math.min(pos - 1, rs.length);
    let j = i;
    while (j < rs.length && !/[\s(),]/.test(rs[j])) j++;
    return [i, j === i ? Math.min(i + 1, rs.length) : j];
  }

  // A coloured copy of the text lies under the field, the field's own text is transparent. The server names
  // the tokens; until it answers, those around an edit move with the text.
  function colours(input) {
    const layer = el("span", "jql-hl"), line = el("span");
    layer.setAttribute("aria-hidden", "true");
    layer.append(line);
    input.before(layer);
    let text = "", tokens = [], bad = null, known = null; // positions in UTF-16; known: the query of the tokens

    const scroll = () => {
      const x = input.scrollLeft;
      line.style.transform = x ? "translateX(" + -x + "px)" : "";
      line.classList.toggle("moved", x !== 0);
    };
    function draw() {
      const cuts = new Set([0, text.length]);
      for (const x of bad ? [...tokens, bad] : tokens) cuts.add(x.from).add(x.to);
      const at = [...cuts].sort((a, b) => a - b), parts = [];
      let k = 0;
      for (let i = 0; i + 1 < at.length; i++) {
        while (k < tokens.length && tokens[k].to <= at[i]) k++;
        const cls = [];
        if (tokens[k] && tokens[k].from <= at[i]) cls.push("tok-" + tokens[k].kind);
        if (bad && bad.from <= at[i] && at[i] < bad.to) cls.push("tok-bad");
        const s = text.slice(at[i], at[i + 1]);
        parts.push(cls.length ? el("span", cls.join(" "), s) : s);
      }
      if (bad && bad.from === text.length) parts.push(el("span", "tok-bad", " ")); // something is missing at the end
      line.replaceChildren(...parts);
      input.classList.toggle("lit", text !== "");
      scroll();
    }
    function move(v) {
      if (v === text) return;
      const most = Math.min(v.length, text.length), d = v.length - text.length;
      let a = 0, z = 0;
      while (a < most && v[a] === text[a]) a++;
      while (z < most - a && v[v.length - 1 - z] === text[text.length - 1 - z]) z++;
      const end = text.length - z, word = /^[\p{L}\p{N}_-]*$/u.test(v.slice(a, v.length - z));
      const moved = (x) => {
        if (x.to < a || (x.to === a && !word)) return x;
        if (x.from >= end) return { ...x, from: x.from + d, to: x.to + d };
        const r = { ...x, from: Math.min(x.from, a), to: Math.max(x.to, end) + d };
        return r.to > r.from ? r : null;
      };
      text = v;
      tokens = tokens.map(moved).filter(Boolean);
      // an edit can join two tokens: the first one keeps the place
      tokens = tokens.filter((x, i) => !i || x.from >= tokens[i - 1].to);
      bad = bad && bad.to > bad.from ? moved(bad) : null;
      draw();
    }
    const api = {
      set(q, list) {
        if (q !== input.value || !list) return;
        const at = [0];
        for (const c of q) at.push(at[at.length - 1] + c.length);
        text = known = q;
        tokens = list.map((x) => ({ kind: x.kind, from: at[x.from], to: at[x.to] }));
        draw();
      },
      // pos: in characters from 1, 0 for no error
      error(q, pos) {
        move(input.value);
        const rs = Array.from(q), was = bad;
        bad = null;
        if (pos > 0 && q === text) {
          const [i, j] = wordAt(rs, pos), from = rs.slice(0, i).join("").length;
          const t = tokens.find((x) => x.from === from);
          bad = { from, to: known === q && t ? t.to : rs.slice(0, j).join("").length };
        }
        if (bad || was) draw();
      },
      // for a text whose suggestions nobody asks for
      async check() {
        const q = input.value;
        move(q);
        if (known === q) return;
        if (!q.trim()) { api.set(q, []); return; }
        try { api.set(q, (await askServer(q, 0)).tokens); } catch { /* the next answer colours it */ }
      },
    };
    for (const e of ["input", "change", "focus"]) input.addEventListener(e, () => move(input.value));
    input.addEventListener("scroll", scroll);
    for (const e of ["keyup", "pointerup", "blur"]) input.addEventListener(e, () => requestAnimationFrame(scroll));
    new ResizeObserver(scroll).observe(input);
    if (input.value === input.defaultValue) api.set(input.value, JSON.parse(input.dataset.jqlTokens || "[]"));
    else api.check();
    return api;
  }
  // the browser puts the typed text back after the scripts
  addEventListener("pageshow", () => document.querySelectorAll("input[data-jql-suggest]").forEach((i) => boxes.get(i)?.colour.check()));

  function fill(box, e, q, pick) {
    box.textContent = "";
    const msg = el("span", "msg", e.pos > 0 ? T("js.jqlsuggest.err_at", e.pos, e.message) : e.message);
    msg.id = box.id + "-msg";
    box.append(msg);
    if (e.pos > 0) {
      const rs = Array.from(q || ""), [i, j] = wordAt(rs, e.pos);
      const code = el("code", "jql-ctx");
      code.append(rs.slice(Math.max(0, i - 24), i).join(""), el("mark", null, rs.slice(i, j).join("") || "␣"), rs.slice(j, j + 24).join(""));
      box.append(code);
    }
    if (!pick || !e.fixes || !e.fixes.length) return;
    const row = el("div", "jql-fixes");
    row.append(el("span", null, T("js.jqlsuggest.fixes")));
    for (const f of e.fixes) {
      const b = el("button", "yt-btn", f.text);
      b.type = "button";
      b.addEventListener("click", () => pick(f.query));
      row.append(b);
    }
    box.append(row);
  }

  function caretAt(field, pos) {
    const v = field.value, u = pos > 0 ? toUnits(v, pos - 1) : v.length;
    field.setSelectionRange(u, u);
  }

  function boxKeys(box, field, close) {
    box.addEventListener("keydown", (e) => {
      const all = [...box.querySelectorAll("button")], i = all.indexOf(document.activeElement);
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        close();
        field.focus();
      } else if (i >= 0 && (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "ArrowRight" || e.key === "ArrowLeft")) {
        e.preventDefault();
        all[(i + (e.key === "ArrowDown" || e.key === "ArrowRight" ? 1 : all.length - 1)) % all.length].focus();
      }
    });
  }

  // false means an error under the field
  async function checkField(field, retry) {
    const q = field.value;
    if (!q.trim()) return true;
    let res;
    try {
      res = await askServer(q, 0, AbortSignal.timeout(CHECK_MS));
    } catch (e) {
      if (e.status === 0) throw e; // the dialog reports the connection
      return true;                 // the save itself decides
    }
    if (field.value !== q) return false;
    if (!res.error) return true;
    let box = field.parentElement.nextElementSibling;
    if (!box || !box.classList.contains("jql-err")) {
      box = el("div", "jql-err pinned static");
      box.id = "jql-err-dlg";
      field.parentElement.after(box);
      const close = () => { box.hidden = true; field.removeAttribute("aria-invalid"); field.removeAttribute("aria-describedby"); };
      boxKeys(box, field, close);
      field.addEventListener("input", close);
      field.closest("dialog").addEventListener("close", close);
      field.addEventListener("keydown", (e) => { if (e.key === "Escape" && !box.hidden) { e.preventDefault(); close(); } });
    }
    box.setAttribute("role", "alert");
    box.hidden = false;
    fill(box, res.error, q, (fixed) => { field.value = fixed; box.hidden = true; retry(); });
    field.setAttribute("aria-invalid", "true");
    field.setAttribute("aria-describedby", box.id + "-msg");
    field.focus();
    caretAt(field, res.error.pos);
    return false;
  }
  window.TBJql = { checkField };

  document.addEventListener("pointerdown", (e) => { if (shownBox && !shownBox.wrap.contains(e.target)) shownBox.unpin(300); });

  const state = new WeakMap(); // keys of the values being checked and shown
  document.addEventListener("submit", (e) => {
    const form = e.target;
    if (e.defaultPrevented || form.method === "dialog") return;
    const enter = forced;
    forced = null;
    const asked = [...form.elements].filter((i) => i.matches("input[data-jql-suggest]") && i.value.trim() &&
      (i === enter || e.submitter || i.value !== i.defaultValue));
    if (!asked.length) return;
    e.preventDefault();
    const key = asked.map((i) => i.value).join("\n");
    const st = state.get(form) || {};
    state.set(form, st);
    if (st.busy === key || (!enter && !e.submitter && st.shown === key)) return; // change right after Enter
    st.busy = key;
    check(form, asked, key, st, enter || (e.submitter && asked[0]));
  });

  async function alive() {
    try {
      await TBErr.fetch("/api/v1/ping", { signal: AbortSignal.timeout(CHECK_MS) });
      return true;
    } catch (e) {
      return e.status !== 0; // a slow board is not a lost connection
    }
  }

  async function check(form, asked, key, st, urgent) {
    let answers = [];
    try {
      const signal = AbortSignal.timeout(CHECK_MS);
      answers = await Promise.all(asked.map((i) => askServer(i.value, 0, signal)));
    } catch (e) {
      // offline, following would end on the browser's error page
      if (e.status === 0 || (!e.status && !await alive())) { st.busy = ""; return; }
    }
    if (st.busy !== key) return;
    st.busy = "";
    if (asked.map((i) => i.value).join("\n") !== key) return; // more was typed
    const bad = answers.findIndex((r) => r.error);
    if (bad < 0) { HTMLFormElement.prototype.submit.call(form); return; }
    st.shown = key;
    const field = asked[bad];
    boxes.get(field).show(answers[bad], field.value, !!urgent || document.activeElement === field, () => { st.shown = ""; });
  }

  // auto-refresh replaces the markup: an observer catches the new fields
  const done = new WeakSet();
  function scan() {
    document.querySelectorAll("input[data-jql-suggest]").forEach((input) => {
      if (done.has(input)) return;
      done.add(input);
      attach(input, ++seqId);
    });
  }
  scan();
  const root = document.getElementById("main");
  if (root) new MutationObserver(scan).observe(root, { childList: true, subtree: true });

  function attach(input, n) {
    const wrap = input.closest(".yt-query") || input.parentElement;
    const listId = "jql-sg-" + n;
    // does not block auto-refresh: the list is open only with the field focused, which typing() sees
    const pop = el("div", "jql-pop");
    pop.hidden = true;
    const list = el("div");
    list.id = listId;
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", T("js.jqlsuggest.label"));
    const foot = el("div", "pf");
    foot.setAttribute("aria-hidden", "true");
    [["↑↓", "choose"], ["Tab", "insert"], ["Enter", "search"], ["Ctrl Space", "suggest"]].forEach(([k, w]) => {
      foot.append(el("span", null, k + " " + T("js.jqlsuggest.k_" + w)));
    });
    pop.append(list, foot);
    wrap.append(pop);

    const err = el("div", "jql-err");
    err.id = "jql-err-" + n;
    err.hidden = true;
    wrap.append(err);

    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-haspopup", "listbox");
    input.setAttribute("aria-controls", listId);
    input.setAttribute("aria-expanded", "false");

    let items = [];
    let active = -1;
    let explicit = false; // picked by arrows or mouse: Enter inserts rather than searches
    let timer = 0;
    let ctl = null;
    let mySeq = 0;
    let lastErr = null;
    let lastFrom = 0;
    let askQ = null;     // caret in UTF-16
    let askSel = 0;
    let shownQ = null;
    let shownSel = 0;
    let pinned = null;   // stays until fixed or closed
    const described = input.getAttribute("aria-describedby");

    const colour = colours(input);
    let pageErr = Number(input.dataset.jqlBad) || 0; // the error the page itself tells about
    colour.error(input.defaultValue, pageErr);

    const isOpen = () => !pop.hidden;

    function close() {
      clearTimeout(timer);
      pop.hidden = true;
      pop.classList.remove("yt-pop");
      active = -1;
      explicit = false;
      input.setAttribute("aria-expanded", "false");
      input.removeAttribute("aria-activedescendant");
    }

    function mark() {
      const opts = list.querySelectorAll(".opt");
      opts.forEach((o, i) => o.classList.toggle("cur", i === active));
      if (active >= 0 && opts[active]) {
        input.setAttribute("aria-activedescendant", opts[active].id);
        opts[active].scrollIntoView({ block: "nearest" });
      } else {
        input.removeAttribute("aria-activedescendant");
      }
    }

    function render(res) {
      list.textContent = "";
      items = res.items || [];
      let shortcutHead = false;
      if (items.length) {
        const head = res.context === "value" && res.field
          ? T("js.jqlsuggest.values_of", res.field)
          : T("js.jqlsuggest.ctx_" + (["field", "operator", "keyword", "order"].includes(res.context) ? res.context : "other"));
        list.append(groupHead(head));
      }
      items.forEach((it, i) => {
        if (it.kind === "shortcut" && !shortcutHead) {
          shortcutHead = true;
          list.append(groupHead(T("js.jqlsuggest.instead")));
        }
        const o = el("div", "opt");
        o.id = listId + "-" + i;
        o.setAttribute("role", "option");
        o.dataset.index = String(i);
        if (it.kind === "shortcut") {
          o.append(el("b", null, it.text));
        } else if (it.kind === "value" && it.category && it.color) {
          const p = el("span", "pill", it.text);
          p.style.setProperty("--st", it.color);
          o.append(p);
        } else {
          o.append(el("span", "ot", it.text));
        }
        const right = [];
        if (it.category && it.kind === "value") right.push(it.category);
        if (it.count != null) right.push(String(it.count));
        const note = right.length ? right.join(" · ") : (it.hint || "");
        if (note) o.append(el("span", "oh", note));
        for (const n of o.children) n.title = n.textContent;
        list.append(o);
      });
      active = items.length ? 0 : -1;
      explicit = false;
      lastFrom = items.length ? items[0].from : res.pos;
      shownQ = askQ;
      shownSel = askSel;
      const open = items.length > 0;
      pop.hidden = !open;
      pop.classList.toggle("yt-pop", open);
      pop.style.setProperty("--at", input.offsetLeft + "px");
      input.setAttribute("aria-expanded", open ? "true" : "false");
      mark();
    }

    function groupHead(text) {
      const g = el("div", "grp", text);
      g.setAttribute("role", "presentation");
      return g;
    }

    // "status = " in the middle of typing is not an error
    function showError(res) {
      lastErr = res && res.error ? { e: res.error, from: lastFrom, q: res.q, asked: askQ } : null;
      paintError();
    }
    // the field fires change next, which would open the message again
    function unpin(later) {
      if (!pinned) return;
      const done = pinned.done;
      pinned = null;
      shownBox = null;
      err.classList.remove("pinned");
      err.removeAttribute("role");
      if (later) setTimeout(done, later); else done();
      paintError();
    }
    function show(res, q, focus, done) {
      const e = res.error;
      if (shownBox) shownBox.unpin();
      close();
      mySeq++;
      if (ctl) ctl.abort();
      const server = document.querySelector('.jql-problem[data-jql-problem="' + input.name + '"]');
      if (server) server.remove();
      pageErr = 0;
      colour.set(q, res.tokens);
      pinned = { e, q, done };
      shownBox = { wrap, unpin };
      lastErr = null;
      err.classList.add("pinned");
      err.setAttribute("role", "alert");
      paintError();
      if (focus) {
        input.focus();
        caretAt(input, e.pos);
      }
    }
    boxes.set(input, { show, colour });
    boxKeys(err, input, () => unpin());

    function paintError() {
      if (pinned) {
        colour.error(pinned.q, pinned.e.pos);
        err.hidden = false;
        wrap.classList.add("bad");
        input.setAttribute("aria-invalid", "true");
        input.setAttribute("aria-describedby", err.id + "-msg");
        if (pinned.drawn) return; // a redraw would take focus from the variant button
        pinned.drawn = true;
        fill(err, pinned.e, pinned.q, (fixed) => {
          unpin();
          input.value = fixed;
          colour.error(fixed, 0);
          forced = input;
          input.form.requestSubmit();
        });
        return;
      }
      const shown = !!lastErr && (document.activeElement !== input || (lastErr.e.pos > 0 && lastErr.e.pos - 1 < lastErr.from));
      if (shown) colour.error(lastErr.q, lastErr.e.pos);
      else colour.error(input.defaultValue, pageErr);
      err.hidden = !shown;
      err.textContent = "";
      if (shown) input.setAttribute("aria-invalid", "true");
      else input.removeAttribute("aria-invalid");
      wrap.classList.toggle("bad", shown);
      if (!shown) {
        if (described && document.getElementById(described)) {
          input.setAttribute("aria-describedby", described);
          input.setAttribute("aria-invalid", "true");
        } else input.removeAttribute("aria-describedby");
        return;
      }
      input.setAttribute("aria-describedby", err.id + "-msg");
      fill(err, lastErr.e, lastErr.q);
    }

    async function ask() {
      if (ctl) ctl.abort();
      ctl = new AbortController();
      const me = ++mySeq;
      const q = input.value;
      const sel = input.selectionStart == null ? q.length : input.selectionStart;
      askQ = q;
      askSel = sel;
      const pos = toRunes(q, sel);
      let res;
      try {
        res = await askServer(q, pos, ctl.signal);
      } catch (e) {
        if (e.name !== "AbortError" && me === mySeq) close();
        return;
      }
      colour.set(q, res.tokens);
      if (me !== mySeq || input.value !== q) return;
      render(res);
      showError(res);
    }

    function schedule(ms) {
      clearTimeout(timer);
      timer = setTimeout(ask, ms);
    }

    function accept(i) {
      const it = items[i];
      if (!it) return;
      // from and to are stale, inserting would corrupt the query
      if (input.value !== shownQ || input.selectionStart !== shownSel) {
        mySeq++;
        if (ctl) ctl.abort();
        close();
        ask();
        return;
      }
      const v = input.value;
      const a = toUnits(v, it.from), b = toUnits(v, it.to);
      input.value = v.slice(0, a) + it.insert + v.slice(b);
      const caret = a + it.insert.length;
      input.setSelectionRange(caret, caret);
      colour.error(input.value, 0);
      close();
      ask(); // after a field comes an operator, after an operator values
    }

    function move(d) {
      if (!items.length) return;
      active = (active + d + items.length) % items.length;
      explicit = true;
      mark();
    }

    input.addEventListener("input", () => { unpin(); mySeq++; if (ctl) ctl.abort(); schedule(DEBOUNCE_MS); });
    input.addEventListener("blur", () => {
      close();
      mySeq++;
      if (ctl) ctl.abort();
      if (lastErr && lastErr.asked !== input.value) lastErr = null;
      paintError();
      colour.check();
    });
    // the list of the old position is stale
    const caretMoved = () => {
      if (pinned || input.value !== askQ || input.selectionStart === askSel) return;
      mySeq++;
      if (ctl) ctl.abort();
      close();
      schedule(DEBOUNCE_MS);
    };
    input.addEventListener("keyup", caretMoved);
    input.addEventListener("click", caretMoved);
    input.addEventListener("focus", () => paintError());
    input.addEventListener("keydown", (e) => {
      if (e.isComposing) return;
      if (e.ctrlKey && !e.altKey && !e.metaKey && (e.code === "Space" || e.key === " ")) {
        e.preventDefault();
        unpin();
        clearTimeout(timer);
        ask();
        return;
      }
      if (e.altKey || e.metaKey || e.ctrlKey) return;
      if (pinned && (e.key === "ArrowDown" || e.key === "Escape")) {
        e.preventDefault();
        e.stopPropagation();
        const first = err.querySelector("button");
        if (e.key === "Escape") unpin();
        else if (first) first.focus();
        return;
      }
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!isOpen()) { ask(); return; }
        move(e.key === "ArrowDown" ? 1 : -1);
      } else if (e.key === "Tab" && !e.shiftKey && isOpen() && active >= 0) {
        e.preventDefault();
        accept(active);
      } else if (e.key === "Enter") {
        if (isOpen() && explicit && active >= 0) { e.preventDefault(); accept(active); return; }
        mySeq++;
        if (ctl) ctl.abort();
        close();
        // the board's form has two fields, so the browser does not submit it on Enter
        e.preventDefault();
        forced = input;
        input.form.requestSubmit();
      } else if (e.key === "Escape" && isOpen()) {
        e.preventDefault();
        e.stopPropagation();
        mySeq++;
        if (ctl) ctl.abort();
        close();
        colour.check();
      } else if (e.key === "Escape") {
        // a request may be on its way: abort it
        mySeq++;
        if (ctl) ctl.abort();
        clearTimeout(timer);
        colour.check();
      }
    });
    // mousedown keeps focus; hover changes only the highlight
    pop.addEventListener("mousedown", (e) => e.preventDefault());
    pop.addEventListener("click", (e) => {
      const o = e.target.closest(".opt");
      if (o) accept(Number(o.dataset.index));
    });
    pop.addEventListener("mousemove", (e) => {
      const o = e.target.closest(".opt");
      if (o && Number(o.dataset.index) !== active) { active = Number(o.dataset.index); mark(); }
    });
  }
})();
