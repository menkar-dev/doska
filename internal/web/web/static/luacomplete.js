// What the Lua editor offers at the cursor and tells on hover: the types come from /api/v1/extension-api.
(() => {
  const NAME = /[A-Za-z_]\w*/y;

  // tokens up to the end of src; the last one has open: true when src ends inside a string or a comment
  function lex(src) {
    const out = [];
    let i = 0;
    const long = (at) => { const m = /\[(=*)\[/y; m.lastIndex = at; const r = m.exec(src); return r && r[1].length; };
    while (i < src.length) {
      const c = src[i], from = i;
      if (/\s/.test(c)) { i++; continue; }
      const comment = src.startsWith("--", i), level = c === "[" ? long(i) : comment ? long(i + 2) : null;
      if (level !== null && level !== undefined) {
        const end = src.indexOf("]" + "=".repeat(level) + "]", i);
        i = end < 0 ? src.length : end + level + 2;
        out.push({ t: comment ? "comment" : "str", v: "", from, to: i, open: end < 0 });
      } else if (comment) {
        const end = src.indexOf("\n", i);
        i = end < 0 ? src.length : end;
        out.push({ t: "comment", v: "", from, to: i, open: end < 0 });
      } else if (c === '"' || c === "'") {
        i++;
        while (i < src.length && src[i] !== c && src[i] !== "\n") i += src[i] === "\\" ? 2 : 1;
        i = Math.min(i, src.length);
        const open = i >= src.length;
        out.push({ t: "str", v: src.slice(from + 1, i), from, to: open ? i : i + 1, open });
        i = open ? i : i + 1;
      } else {
        NAME.lastIndex = i;
        const m = NAME.exec(src);
        if (m) { i += m[0].length; out.push({ t: "name", v: m[0], from, to: i }); continue; }
        const op = /^(\.\.\.?|[=~<>]=|::|\d[\w.]*|.)/s.exec(src.slice(i, i + 40))[0];
        i += op.length;
        out.push({ t: /^\d/.test(op) ? "num" : "op", v: op, from, to: i });
      }
    }
    return out;
  }

  const OPEN = { ")": "(", "]": "[", "}": "{" };
  const isOp = (t, v) => !!t && t.t === "op" && t.v === v;

  class Doc {
    constructor(api, tokens, inTests, settings) {
      Object.assign(this, { api, tokens: tokens.filter((t) => t.t !== "comment" || t.open), inTests, settings });
      this.vars = new Map();
      this.scan();
    }

    items(type) {
      if (type === this.api.settings) return this.settings;
      // what stands for a value or a list of them: its class
      const one = !this.api.classes[type] && /\|/.test(type || "") && type.split(/[|()[\]]+/).find((t) => t.includes(".") && this.api.classes[t]);
      if (one) return this.items(one);
      const list = this.api.classes[type];
      return !list ? [] : type === "" ? list.filter((x) => (this.inTests ? x.name !== "doska" && !x.rules : !x.tests)) : list;
    }

    // what is reached from x by a name, an index or a call
    member(x, name) { return x && this.items(x.type).find((i) => i.name === name); }
    element(x) {
      const list = x && (x.type || "").match(/(?:^|\|)(\([^)]*\)|[^|]*)\[\]$/);
      return list ? { type: list[1].replace(/^\(|\)$/g, ""), values: x.values } : null;
    }

    result(x) {
      const m = x && (x.type || "").match(/^fun\(.*\): (.+)$/);
      return m ? { type: m[1] } : null;
    }

    // the type of the chain that starts at token i, and the token after it
    chain(i, stop) {
      const first = this.tokens[i];
      if (!first || first.t !== "name") return { x: null, i };
      let x = this.vars.get(first.v) || this.member({ type: "" }, first.v) || null;
      let j = i + 1;
      for (; j < stop;) {
        const t = this.tokens[j], n = this.tokens[j + 1];
        if ((isOp(t, ".") || isOp(t, ":")) && n && n.t === "name" && j + 1 < stop) { x = this.member(x, n.v) || null; j += 2; } else if (isOp(t, "[") || isOp(t, "(")) {
          const end = this.close(j, stop);
          if (end < 0) break;
          x = isOp(t, "[") ? this.element(x) : this.result(x);
          j = end + 1;
        } else break;
      }
      return { x, i: j };
    }

    close(i, stop) {
      for (let depth = 0, j = i; j < stop; j++) {
        const v = this.tokens[j].t === "op" && this.tokens[j].v;
        if (v === "(" || v === "[" || v === "{") depth++;
        else if (v && OPEN[v] && --depth === 0) return j;
      }
      return -1;
    }

    // the chain that ends right before token end
    before(end) {
      let i = end - 1;
      for (;;) {
        while (i >= 0 && this.tokens[i].t === "op" && (this.tokens[i].v === ")" || this.tokens[i].v === "]")) {
          let depth = 0;
          for (; i >= 0; i--) {
            const v = this.tokens[i].t === "op" && this.tokens[i].v;
            if (v && OPEN[v]) depth++;
            else if ((v === "(" || v === "[" || v === "{") && --depth === 0) break;
          }
          i--;
        }
        if (i < 0 || this.tokens[i].t !== "name") return null;
        if (i > 1 && (isOp(this.tokens[i - 1], ".") || isOp(this.tokens[i - 1], ":"))) { i -= 2; continue; }
        return this.chain(i, end).x;
      }
    }

    scan() {
      const T = this.tokens;
      for (let i = 0; i < T.length; i++) {
        if (T[i].t !== "name") continue;
        if (T[i].v === "local" && T[i + 1] && T[i + 1].t === "name" && T[i + 1].v !== "function") {
          const names = this.names(i + 1);
          if (isOp(T[names.i], "=")) {
            const { x } = this.chain(names.i + 1, T.length);
            names.list.forEach((n, k) => this.vars.set(n, k === 0 && x ? x : { type: "any" }));
          } else names.list.forEach((n) => this.vars.set(n, { type: "any" }));
        } else if (T[i].v === "for" && T[i + 1]) {
          const names = this.names(i + 1);
          if (!T[names.i] || T[names.i].v !== "in") { names.list.forEach((n) => this.vars.set(n, { type: "integer" })); continue; }
          const call = T[names.i + 1], each = call && (call.v === "ipairs" || call.v === "pairs") && this.chain(names.i + 3, T.length).x;
          names.list.forEach((n, k) => this.vars.set(n, (k === 1 && this.element(each)) || { type: k === 0 && this.element(each) ? "integer" : "any" }));
        } else if (T[i].v === "function") {
          let j = i + 1;
          while (T[j] && !isOp(T[j], "(")) j++;
          const args = this.names(j + 1).list;
          const at = isOp(T[i - 1], "=") ? this.expected(i) : this.argument(i), want = at && /^fun\(([^)]*)\)/.exec(at.type || "");
          const types = want ? want[1].split(",").map((p) => p.split(":")[1].trim()) : [];
          args.forEach((n, k) => this.vars.set(n, { type: types[k] || "any" }));
        }
      }
    }

    names(i) {
      const list = [];
      for (; this.tokens[i] && this.tokens[i].t === "name" && this.tokens[i].v !== "in"; i++) {
        list.push(this.tokens[i].v);
        if (!isOp(this.tokens[i + 1], ",")) { i++; break; }
        i++;
      }
      return { list, i };
    }

    // the parameter that the value starting at token i is given to
    argument(i) {
      const T = this.tokens;
      let n = 0;
      for (let j = i - 1; j >= 0; j--) {
        const t = T[j];
        if (t.t === "op" && OPEN[t.v]) { j = this.openOf(j); if (j < 0) return null; continue; }
        if (isOp(t, ",")) n++;
        else if (isOp(t, "(")) { const f = this.before(j); return (f && f.params && f.params[n]) || null; } else if (isOp(t, "{") || (t.t === "name" && /^(then|do|return|local)$/.test(t.v))) return null;
      }
      return null;
    }

    openOf(i) {
      for (let depth = 0, j = i; j >= 0; j--) {
        const v = this.tokens[j].t === "op" && this.tokens[j].v;
        if (v && OPEN[v]) depth++;
        else if ((v === "(" || v === "[" || v === "{") && --depth === 0) return j;
      }
      return -1;
    }

    // the innermost table open at token end: what it is and the keys it has
    table(end) {
      const T = this.tokens, used = new Set();
      for (let j = end - 1; j >= 0; j--) {
        const t = T[j];
        if (t.t === "op" && OPEN[t.v]) { j = this.openOf(j); if (j < 0) return null; continue; }
        if (isOp(t, "(")) return null;
        if (isOp(t, "=") && T[j - 1] && T[j - 1].t === "name") used.add(T[j - 1].v);
        if (isOp(t, "{")) { const x = this.tableAt(j); return x && { ...x, type: x.type === this.api.settings_type ? this.api.settings : x.type, used }; }
      }
      return null;
    }

    tableAt(j) {
      const T = this.tokens, p = T[j - 1];
      if (!p) return null;
      if (isOp(p, "=") && T[j - 2] && T[j - 2].t === "name") { const outer = this.table(j - 2); return outer && this.member(outer, T[j - 2].v); }
      if (isOp(p, "(")) return this.argument(j);
      if (isOp(p, "{") || isOp(p, ",")) return this.argument(j) || this.element(this.table(j));
      // f { } and f "name" { }
      const f = p.t === "str" ? this.before(j - 1) : p.t === "name" ? this.before(j) : null;
      return (f && f.params && f.params[p.t === "str" ? 1 : 0]) || null;
    }

    // whose value stands at token i: the other side of a comparison, a key of a table, an element of its list
    expected(i) {
      const T = this.tokens, p = T[i - 1];
      if (isOp(p, "==") || isOp(p, "~=")) return this.before(i - 1);
      if (isOp(p, "=") && T[i - 2] && T[i - 2].t === "name") { const t = this.table(i - 2); return t && this.member(t, T[i - 2].v); }
      if (isOp(p, "{") || isOp(p, ",")) return this.element(this.table(i)) || this.argument(i);
      return isOp(p, "(") ? this.argument(i) : null;
    }
  }

  function valuesOf(api, x, own) {
    if (!x) return [];
    if (x.options) return x.options.map((v) => ({ label: v }));
    if (x.values === "status") return own.statuses.map((s) => ({ label: s.key, detail: s.label, info: s.category }));
    if (x.values === "label") return api.labels.map((l) => ({ label: l.key, detail: l.name === l.key ? "" : l.name }));
    if (x.values) return (api.values[x.values] || []).map((v) => ({ label: v }));
    return /^"/.test(x.type || "") ? x.type.split("|").map((v) => ({ label: v.slice(1, -1) })).filter((v) => v.label) : [];
  }

  const kind = (x) => (x.params ? "function" : /^doska|\[\]$|^table/.test(x.type || "") ? "class" : "property");
  const typed = (x) => (x.type ? x.type + (x.optional ? "?" : "") : "");
  const option = (x) => ({ label: x.name, type: kind(x), detail: typed(x), info: x.doc || undefined });

  // the settings of the manifest being edited; prev while it is not JSON
  function settingsOf(text, prev) {
    let m;
    try { m = JSON.parse(text); } catch (e) { return prev; }
    const list = m && Array.isArray(m.settings) ? m.settings.filter((s) => s && typeof s.key === "string") : [];
    const lang = document.documentElement.lang;
    return list.map((s) => ({
      name: s.key,
      type: s.type === "text" || s.type === "choice" ? "string" : String(s.type),
      options: s.type === "choice" && Array.isArray(s.options) ? s.options.map(String) : undefined,
      optional: !s.required && s.default === undefined && s.type !== "boolean",
      doc: s.title && typeof s.title === "object" ? s.title[lang] || s.title.en : s.title && String(s.title),
    }));
  }

  // a test file has its own statuses when it names them
  function statusesOf(api, src, inTests) {
    if (!inTests) return api.statuses;
    const at = src.search(/\bstatuses\s*=/), own = [];
    if (at >= 0) for (const m of src.slice(at).matchAll(/\bkey\s*=\s*["']([^"']+)["'](?:\s*,\s*label\s*=\s*["']([^"']*)["'])?/g)) own.push({ key: m[1], label: m[2] || "" });
    return own.length ? own : api.test_statuses;
  }

  // { from, options } at pos, null when there is nothing to offer
  function complete(api, src, pos, o) {
    const tokens = lex(src.slice(0, pos)), last = tokens[tokens.length - 1];
    if (last && last.t === "comment" && last.open) return null;
    const d = new Doc(api, tokens, o.inTests, o.settings), T = d.tokens;
    const own = { statuses: statusesOf(api, src, o.inTests) };
    if (last && last.t === "str" && last.open) {
      const options = valuesOf(api, d.expected(T.length - 1), own);
      return options.length ? { from: last.from + 1, options: options.map((v) => ({ ...v, type: "enum" })) } : null;
    }
    const word = last && last.t === "name" && last.to === pos ? last : null;
    const end = word ? T.length - 1 : T.length, prev = T[end - 1], from = word ? word.from : pos;
    if (isOp(prev, ".") || isOp(prev, ":")) {
      const x = d.before(end - 1);
      // a text has the functions of the library after ":" only
      const list = !x || (x.type === "string" && x.name !== "string" && isOp(prev, ".")) ? [] : d.items(x.type).filter((i) => !i.old);
      return list.length ? { from, options: list.map(option) } : null;
    }
    if (last && last.t === "num" && last.to === pos) return null;
    if (isOp(prev, "{") || isOp(prev, ",") || isOp(prev, ";")) {
      const t = d.table(end), list = t ? d.items(t.type).filter((x) => !t.used.has(x.name)) : [];
      if (list.length) return { from, options: list.map((x) => ({ ...option(x), apply: x.name + " = " })) };
    }
    const quoted = valuesOf(api, d.expected(end), own).map((v) => ({ ...v, type: "enum", label: JSON.stringify(v.label), boost: 2 }));
    if (!word && !quoted.length && !o.explicit) return null;
    return {
      from,
      options: [...quoted,
        ...[...d.vars].filter(([n]) => !word || n !== word.v).map(([n, x]) => ({ label: n, type: "variable", detail: x.type === "any" ? "" : typed(x), boost: 1 })),
        ...d.items("").map(option), ...api.keywords.map((k) => ({ label: k, type: "keyword" }))],
    };
  }

  // what is known of the name at pos: { from, to, name, type, doc }
  function describe(api, src, pos, o) {
    const all = lex(src), at = all.find((t) => t.from <= pos && pos <= t.to && t.t === "name");
    if (!at) return null;
    const d = new Doc(api, all, o.inTests, o.settings), i = d.tokens.indexOf(at);
    let x = null;
    if (isOp(d.tokens[i - 1], ".") || isOp(d.tokens[i - 1], ":")) x = d.member(d.before(i - 1), at.v);
    else if (isOp(d.tokens[i + 1], "=") && !(d.tokens[i - 1] && d.tokens[i - 1].v === "local")) { const t = d.table(i); x = t && d.member(t, at.v); } else x = d.vars.get(at.v) || d.member({ type: "" }, at.v);
    return x && x.type && x.type !== "any" ? { from: at.from, to: at.to, name: at.v, type: typed(x), doc: x.doc || "" } : null;
  }

  window.LuaComplete = { complete, describe, settingsOf };
})();
