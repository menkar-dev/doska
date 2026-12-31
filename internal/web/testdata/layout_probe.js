// The layout probe: run on any page, it returns the faults of place as plain data.
//   overlap   two texts lie over each other
//   edge      a text crosses the edge of a box a reader can see
//   cut       a part of a text is clipped away and nothing says so: no ellipsis, no clamp, no scrolling
//   tight     a text touches the edge of its box or of the window
//   covered   a part of a text is under another box
//   sideways  the page is wider than the window
//   shown     what a state hides is laid out
// A text is measured by the Range rects of its node, narrowed to the ink of its glyphs: the rect is as tall as the font,
// whatever the letters. Layers are hit-tested only where they can meet: out-of-flow boxes and what they cross.
// Not faults: what scrolls away, a line cut with an ellipsis or a clamp, a text hidden whole, the page behind an open
// window, a scrolled line under a sticky heading.
(function layoutProbe(opts) {
  "use strict";
  const o = Object.assign({ root: "", tightInline: 3, tightBlock: 1, scrolled: false, over: [], hidden: [], skip: [] }, opts || {});
  const t0 = performance.now();
  const docEl = document.documentElement, body = document.body;
  const VW = docEl.clientWidth, VH = docEl.clientHeight;
  const root = (o.root && document.querySelector(o.root)) || body;
  for (const a of document.getAnimations()) { try { a.finish(); } catch (_) { /* an endless one goes on */ } }

  const INF = 1e9, SIDES = ["l", "t", "r", "b"];
  const meet = (a, b) => ({ l: Math.max(a.l, b.l), t: Math.max(a.t, b.t), r: Math.min(a.r, b.r), b: Math.min(a.b, b.b) });
  const memo = (fn) => { const m = new Map(); return (k) => { let v = m.get(k); if (v === undefined) m.set(k, (v = fn(k))); return v; }; };
  const cs = memo((e) => getComputedStyle(e));
  const box = memo((e) => { const b = e.getBoundingClientRect(); return { l: b.left, t: b.top, r: b.right, b: b.bottom }; });
  const shown = memo((e) => e.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true, opacityProperty: true, visibilityProperty: true, contentVisibilityAuto: true }));
  const alpha = memo((c) => {
    if (c === "transparent") return 0;
    const m = /^rgba?\(([^)]+)\)$/.exec(c);
    if (m) { const p = m[1].split(/[,/\s]+/).filter(Boolean); return p.length > 3 ? parseFloat(p[3]) : 1; }
    const s = c.lastIndexOf("/");
    return s < 0 ? 1 : parseFloat(c.slice(s + 1));
  });
  const opacity = memo((e) => (e === docEl ? 1 : parseFloat(cs(e).opacity) * opacity(e.parentElement || docEl)));
  const fill = memo((e) => (!e || e === docEl ? cs(body).backgroundColor : alpha(cs(e).backgroundColor) > 0.05 ? cs(e).backgroundColor : fill(e.parentElement)));

  const name = (e) => {
    const one = (x) => {
      let s = x.tagName.toLowerCase() + (x.id ? "#" + x.id : "");
      for (const c of [...x.classList].slice(0, 3)) s += "." + c;
      for (const a of ["data-col", "data-field", "name"]) if (x.hasAttribute(a) && x.getAttribute(a).length < 24) { s += "[" + a + "=" + x.getAttribute(a) + "]"; break; }
      return s;
    };
    const p = [];
    for (let x = e, i = 0; x && x !== body && x !== docEl && i < 3; x = x.parentElement, i++) p.unshift(one(x));
    return p.join(" > ");
  };
  const where = (e) => (!e ? "the page" : e === body || e === docEl ? "the window" : name(e));
  const short = (s) => { s = s.replace(/\s+/g, " ").trim(); return s.length > 48 ? s.slice(0, 47) + "…" : s; };

  // The sides of a box a reader can see: a border, or the whole box by its fill or shadow.
  const paint = memo((e) => {
    const s = cs(e);
    const side = (k) => { const w = parseFloat(s["border" + k + "Width"]), st = s["border" + k + "Style"]; return w > 0 && st !== "none" && st !== "hidden" && alpha(s["border" + k + "Color"]) > 0.05 ? w : 0; };
    const bw = { l: side("Left"), t: side("Top"), r: side("Right"), b: side("Bottom") };
    const bg = s.backgroundColor, image = s.backgroundImage !== "none";
    const whole = image || s.boxShadow !== "none" || (alpha(bg) > 0.05 && bg !== fill(e.parentElement));
    return { bw, whole, any: whole || bw.l + bw.t + bw.r + bw.b > 0, solid: image || alpha(bg) >= 0.9, inline: s.display === "inline" };
  });
  // Hides what is under it.
  const opaque = memo((e) => {
    if (!shown(e) || opacity(e) < 0.9) return false;
    if (e instanceof SVGElement) return !(e instanceof SVGSVGElement);
    if (/^(IMG|VIDEO|CANVAS|IFRAME|INPUT|SELECT|TEXTAREA)$/.test(e.tagName)) return true;
    return paint(e).solid;
  });

  // What cuts the content of a box: its own overflow and that of the boxes it is laid out in; `by` names the box of each side.
  // Overflow does nothing on an inline box and on the rows and sections of a table.
  const hard = (v) => v === "hidden" || v === "clip";
  const win = (() => {
    const c = { l: -INF, t: -INF, r: INF, b: INF, by: {} }, h = cs(docEl), b = cs(body);
    if (hard(h.overflowX) || hard(b.overflowX)) { c.l = 0; c.r = VW; c.by.l = c.by.r = body; }
    if (hard(h.overflowY) || hard(b.overflowY)) { c.t = 0; c.b = VH; c.by.t = c.by.b = body; }
    return c;
  })();
  // a containing block of fixed boxes, and of absolute ones with any position
  const fixes = (e) => {
    const s = cs(e);
    return s.transform !== "none" || s.filter !== "none" || s.perspective !== "none" || s.containerType !== "normal" || /layout|paint|strict|content/.test(s.contain);
  };
  const topLayer = (e) => e.matches("dialog:modal, :popover-open");
  const none = { l: -INF, t: -INF, r: INF, b: INF, by: {} };
  const clipOf = memo((e) => { // of the box of e
    const pos = cs(e).position;
    if (topLayer(e)) return none;
    let p = e.parentElement;
    if (pos === "fixed") { while (p && p !== body && !fixes(p)) p = p.parentElement; return p && p !== body ? clipIn(p) : none; }
    if (pos === "absolute") while (p && p !== body && cs(p).position === "static" && !fixes(p)) p = p.parentElement;
    return clipIn(p);
  });
  const clipIn = memo((e) => { // of what is inside e
    if (!e || e === body || e === docEl) return win;
    const s = cs(e);
    let c = clipOf(e);
    const x = s.overflowX !== "visible", y = s.overflowY !== "visible";
    if ((x || y) && !/^(inline$|contents|table-(row|column|header|footer))/.test(s.display)) {
      const b = box(e), l = b.l + e.clientLeft, t = b.t + e.clientTop, r = l + e.clientWidth, bt = t + e.clientHeight;
      c = { l: c.l, t: c.t, r: c.r, b: c.b, by: Object.assign({}, c.by) };
      // at the same edge, to a pixel, the inner box wins: it is the one that draws the ellipsis
      if (x && l >= c.l - 1) { c.l = Math.max(l, c.l); c.by.l = e; }
      if (x && r <= c.r + 1) { c.r = Math.min(r, c.r); c.by.r = e; }
      if (y && t >= c.t - 1) { c.t = Math.max(t, c.t); c.by.t = e; }
      if (y && bt <= c.b + 1) { c.b = Math.min(bt, c.b); c.by.b = e; }
    }
    return c;
  });
  // An ellipsis is drawn by a block for its own lines only: not by a flex box, and not for the lines of a block inside it.
  const ellipsis = (by, e) => {
    const s = cs(by);
    if (!/ellipsis/.test(s.textOverflow) || /flex|grid/.test(s.display)) return false;
    for (let p = e; p && p !== by; p = p.parentElement) if (!/^(inline|contents|ruby)/.test(cs(p).display)) return false;
    return true;
  };
  const mayCut = (by, side, run) => {
    if (!by || by === body) return false;
    const s = cs(by), x = side === "l" || side === "r";
    if (/auto|scroll|overlay/.test(x ? s.overflowX : s.overflowY)) return true;
    if (run.vert !== x) return ellipsis(by, run.e);
    return s.webkitLineClamp !== "none" && s.webkitLineClamp !== "";
  };

  // ---- the texts
  const SKIP = /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE|OPTION|OPTGROUP|DATALIST|SELECT|TEXTAREA|TITLE|DESC)$/i;
  const runs = [], nodes = [], range = document.createRange();
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const blank = (c) => c <= 32 || c === 160;
  // What is behind an open window is not the state: a modal dialog, or the page made inert under a card.
  const modal = [...document.querySelectorAll("dialog:modal")].pop();
  const behind = memo((e) => (modal ? !modal.contains(e) : !!e && e !== docEl && (e.inert === true || behind(e.parentElement))));
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const e = n.parentElement, d = n.data;
    if (!e || SKIP.test(e.tagName)) continue;
    let a = 0, b = d.length;
    while (a < b && blank(d.charCodeAt(a))) a++;
    while (b > a && blank(d.charCodeAt(b - 1))) b--;
    if (a === b || !shown(e) || behind(e)) continue;
    range.setStart(n, a);
    range.setEnd(n, b);
    const node = { n, a, e, i: nodes.length, text: d.slice(a, b), runs: [] }, vert = cs(e).writingMode !== "horizontal-tb", clip = clipIn(e);
    for (const q of range.getClientRects()) {
      if (q.width < 0.5 || q.height < 0.5) continue;
      const run = { node, e, vert, clip, r: { l: q.left, t: q.top, r: q.right, b: q.bottom }, cut: {} };
      node.runs.push(run);
      runs.push(run);
    }
    if (node.runs.length) nodes.push(node);
  }

  const canvas = document.createElement("canvas").getContext("2d");
  const inks = new Map();
  const fontOf = (s) => s.font || [s.fontStyle, s.fontWeight, s.fontSize, s.fontFamily].join(" ");
  // The letters of each line of a wrapped text: a line without a "g" has no tail, whatever the other lines have.
  const lineOf = (run) => {
    const node = run.node;
    if (node.runs.length === 1 || run.vert) return node.text;
    if (!node.lines) {
      const tops = [...new Set(node.runs.map((r) => Math.round(r.r.t)))].sort((x, y) => x - y);
      node.lines = tops.map(() => "");
      for (let j = 0; j < node.text.length; j++) {
        if (blank(node.text.charCodeAt(j))) continue;
        range.setStart(node.n, node.a + j);
        range.setEnd(node.n, node.a + j + 1);
        const q = range.getClientRects()[0];
        if (!q) continue;
        let k = 0;
        while (k + 1 < tops.length && tops[k + 1] <= q.top + 1) k++;
        node.lines[k] += node.text[j];
      }
      node.tops = tops;
    }
    return node.lines[node.tops.indexOf(Math.round(run.r.t))] || node.text;
  };
  const ink = (run) => {
    if (run.ink) return run.ink;
    const s = cs(run.e), r = run.r;
    let text = lineOf(run);
    if (s.textTransform === "uppercase") text = text.toUpperCase();
    else if (s.textTransform === "lowercase") text = text.toLowerCase();
    else if (s.textTransform === "capitalize") text = text.replace(/(^|\s)(\S)/g, (m, sp, ch) => sp + ch.toUpperCase());
    const font = fontOf(s), key = font + "\n" + text;
    let m = inks.get(key);
    if (!m) { canvas.font = font; const t = canvas.measureText(text); inks.set(key, (m = { A: t.fontBoundingBoxAscent, D: t.fontBoundingBoxDescent, a: t.actualBoundingBoxAscent, d: t.actualBoundingBoxDescent })); }
    const k = (run.vert ? r.r - r.l : r.b - r.t) / (m.A + m.D);
    let over = (m.A - m.a) * k, under = (m.D - m.d) * k;
    if (!(k > 0.7 && k < 1.4) || !(over >= 0) || !(under >= 0)) over = under = 0;
    // upright lines hang from the top; in a vertical line the tops of the letters look right
    run.ink = run.vert ? { l: r.l + under, t: r.t, r: r.r - over, b: r.b } : { l: r.l, t: r.t + over, r: r.r, b: r.b - under };
    return run.ink;
  };
  const vis = (run) => run.vis || (run.vis = meet(ink(run), run.clip));

  // An exception names the element of the text and, when it has to be exact, the other one: the box or the other text.
  const faults = [], used = new Set();
  const skipped = (rule, e, other) => {
    for (let i = 0; i < o.skip.length; i++) {
      const k = o.skip[i];
      if (k.rule !== rule) continue;
      const hit = (a, b) => a && a.closest(k.sel) && (!k.other || (b && b.closest(k.other)));
      if (hit(e, other) || (rule === "overlap" && hit(other, e))) { used.add(i); return true; }
    }
    return false;
  };
  // run: where the text is, for a picture
  const fault = (rule, e, text, px, more, other, run) => {
    if (skipped(rule, e, other)) return;
    const r = run ? run.r : box(e);
    faults.push(Object.assign({ rule, el: name(e), text: short(text || ""), px: Math.round(px * 10) / 10, at: [r.l, r.t, r.r, r.b].map(Math.round) }, more || {}));
  };

  // ---- cut
  for (const node of nodes) {
    let whole = 0, part = null, lost = null;
    for (const run of node.runs) {
      const c = run.clip, r = run.r, end = run.vert ? "b" : "r", by = c.by[end];
      // the ellipsis is drawn at the content edge: a text that reaches into the padding is already cut there
      if (by && ellipsis(by, run.e) && r[end] > c[end] - parseFloat(cs(by)[run.vert ? "paddingBottom" : "paddingRight"]) + 0.5) run.cut[end] = true;
      if (r.l >= c.l && r.t >= c.t && r.r <= c.r && r.b <= c.b) { whole++; continue; }
      const k = ink(run), out = { l: c.l - k.l, t: c.t - k.t, r: k.r - c.r, b: k.b - c.b };
      if (k.r <= c.l + 0.5 || k.l >= c.r - 0.5 || k.b <= c.t + 0.5 || k.t >= c.b - 0.5) {
        run.gone = true;
        const side = SIDES.reduce((m, s) => (out[s] > out[m] ? s : m), "l");
        if (!mayCut(c.by[side], side, run)) lost = { by: c.by[side], px: run.vert ? r.b - r.t : r.r - r.l };
        continue;
      }
      whole++;
      for (const side of SIDES) {
        if (out[side] < 1) continue;
        run.cut[side] = true;
        if (!mayCut(c.by[side], side, run) && (!part || out[side] > part.px)) part = { by: c.by[side], px: out[side], side, run };
      }
    }
    if (part) fault("cut", node.e, node.text, part.px, { box: where(part.by), side: part.side }, part.by, part.run);
    else if (lost && whole) fault("cut", node.e, node.text, lost.px, { box: where(lost.by), side: "line" }, lost.by);
  }
  // a placeholder is a text too
  for (const e of root.querySelectorAll("input[placeholder]")) {
    if (e.value || e.type === "hidden" || !shown(e) || !e.clientWidth) continue;
    const s = cs(e);
    if (/ellipsis/.test(s.textOverflow)) continue;
    canvas.font = fontOf(s);
    const room = e.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight), w = canvas.measureText(e.placeholder).width;
    if (w - room >= 2) fault("cut", e, e.placeholder, w - room, { box: name(e), side: "placeholder" });
  }

  // A box exactly as high as its lines of text is drawn by the font, like the box of an inline: nothing was laid out tight
  // across the lines. A box lower than the font is squeezed, and that one counts.
  const hugs = (run, b, p) => {
    const lh = cs(run.e).lineHeight, r = run.r, font = run.vert ? r.r - r.l : r.b - r.t;
    const line = lh === "normal" ? font : parseFloat(lh);
    const lines = new Set(run.node.runs.map((x) => Math.round(run.vert ? x.r.l : x.r.t))).size;
    const inner = run.vert ? b.r - b.l - p.bw.l - p.bw.r : b.b - b.t - p.bw.t - p.bw.b;
    return line >= font - 0.5 && Math.abs(inner - lines * line) <= (lh === "normal" ? 2 : 1);
  };

  // In a box that scrolls a text near the edge is on its way under it, not laid out tight.
  const scrolls = (e, side) => {
    const x = side === "l" || side === "r", s = cs(e);
    return /auto|scroll/.test(x ? s.overflowX : s.overflowY) && (x ? e.scrollWidth - e.clientWidth : e.scrollHeight - e.clientHeight) > 1;
  };

  // ---- edge and tight: the boxes the text is in
  const scrolledX = memo((e) => !!e && e !== docEl && (e.scrollLeft > 0 || scrolledX(e.parentElement)));
  const live = runs.filter((r) => !r.gone);
  for (const run of live) {
    const raw = meet(run.r, run.clip);
    let done = false;
    for (let a = run.e; a && a !== body && a !== docEl && !done; a = a.parentElement) {
      const p = paint(a);
      if (!p.any && !p.solid) continue;
      let b = box(a), from = true, to = true;
      if (p.inline) {
        // a wrapped inline is drawn in pieces, and at a line break a piece ends with no padding
        const pieces = [...a.getClientRects()], i = pieces.findIndex((q) => q.left < raw.r && q.right > raw.l && q.top < raw.b && q.bottom > raw.t);
        if (i < 0) continue;
        b = { l: pieces[i].left, t: pieces[i].top, r: pieces[i].right, b: pieces[i].bottom };
        from = i === 0;
        to = i === pieces.length - 1;
      }
      const far = Math.max(o.tightInline, o.tightBlock) + 0.5;
      if (raw.l - b.l - p.bw.l >= far && raw.t - b.t - p.bw.t >= far && b.r - p.bw.r - raw.r >= far && b.b - p.bw.b - raw.b >= far) { if (p.solid) break; continue; }
      const v = vis(run);
      if (v.r <= b.l + 0.5 || v.l >= b.r - 0.5 || v.b <= b.t + 0.5 || v.t >= b.b - 0.5) continue; // not in this box at all
      const out = { l: b.l - v.l, t: b.t - v.t, r: v.r - b.r, b: v.b - b.b };
      let worst = null;
      for (const s of SIDES) if ((p.whole || p.bw[s]) && out[s] >= 1 && (!worst || out[s] > out[worst])) worst = s;
      if (worst) { fault("edge", run.e, run.node.text, out[worst], { box: name(a), side: worst }, a, run); done = true; break; }
      for (const s of SIDES) {
        if (!(p.whole || p.bw[s]) || run.cut[s] || scrolls(a, s)) continue;
        const along = run.vert === (s === "t" || s === "b");
        if (along ? !(s === "l" || s === "t" ? from : to) : p.inline || hugs(run, b, p)) continue;
        const gap = -out[s] - p.bw[s];
        if (gap < (along ? o.tightInline : o.tightBlock) - 0.01 && (!worst || gap < -out[worst] - p.bw[worst])) worst = s;
      }
      if (worst) { fault("tight", run.e, run.node.text, -out[worst] - p.bw[worst], { box: name(a), side: worst }, a, run); done = true; break; }
      if (p.solid && out.l <= 0 && out.t <= 0 && out.r <= 0 && out.b <= 0) break; // its backdrop: nothing farther shows through
    }
    if (done) continue;
    const r = run.r;
    if (r.r <= VW + 0.5 && r.l >= -0.5) {
      const v = vis(run);
      if (!run.cut.l && v.l < o.tightInline && !scrolledX(run.e)) fault("tight", run.e, run.node.text, v.l, { box: "the window", side: "l" }, null, run);
      else if (!run.cut.r && !run.clip.by.r && VW - v.r < o.tightInline) fault("tight", run.e, run.node.text, VW - v.r, { box: "the window", side: "r" }, null, run);
    }
  }

  // ---- covered and foreign edges: hit tests where out-of-flow boxes can meet a text
  const loose = [];
  for (const e of [root, ...root.querySelectorAll("*")]) {
    const s = cs(e);
    if ((s.position === "absolute" || s.position === "fixed" || s.position === "sticky" || s.transform !== "none" || s.float !== "none" || parseFloat(s.marginTop) < 0 || parseFloat(s.marginLeft) < 0 || parseFloat(s.marginRight) < 0 || parseFloat(s.marginBottom) < 0) && shown(e)) {
      const b = box(e);
      if (b.r - b.l > 0.5 && b.b - b.t > 0.5) loose.push(e);
    }
  }
  const looseSet = new Set(loose);
  const inLoose = memo((e) => !!e && e !== docEl && (looseSet.has(e) || (e !== root && inLoose(e.parentElement))));
  const stuck = memo((e) => !!e && e !== docEl && (/sticky|fixed/.test(cs(e).position) || stuck(e.parentElement)));
  const over = (e) => o.over.some((sel) => e.closest(sel));
  const look = (e) => (e ? cs(e).backgroundColor + cs(e).backgroundImage : "page");
  const free = document.createElement("style");
  free.textContent = "*,*::before,*::after{pointer-events:auto!important}";
  document.head.append(free);
  const stackAt = (x, y) => (x < 0 || y < 0 || x >= VW || y >= VH ? null : document.elementsFromPoint(x, y));
  try {
    for (const run of live) {
      const raw = run.r;
      if (!inLoose(run.e) && !loose.some((e) => { const b = box(e); return b.l < raw.r && b.r > raw.l && b.t < raw.b && b.b > raw.t && !e.contains(run.e); })) continue;
      const v = vis(run);
      const x0 = v.l + 0.75, x1 = v.r - 0.75, y0 = v.t + 0.75, y1 = v.b - 0.75, pts = [];
      if (x1 < x0 || y1 < y0) continue;
      const n = Math.max(2, Math.min(24, Math.ceil((run.vert ? y1 - y0 : x1 - x0) / 8)));
      for (let i = 0; i <= n; i++) pts.push(run.vert ? [(x0 + x1) / 2, y0 + ((y1 - y0) * i) / n] : [x0 + ((x1 - x0) * i) / n, (y0 + y1) / 2]);
      pts.push([x0, y0], [x1, y0], [x0, y1], [x1, y1]);
      const len = run.vert ? y1 - y0 : x1 - x0;
      let seen = 0, under = 0, top = null;
      const backs = new Map();
      for (const [x, y] of pts) {
        const st = stackAt(x, y), i = st ? st.indexOf(run.e) : -1;
        if (i < 0) continue;
        seen++;
        const cover = st.slice(0, i).find(opaque);
        if (cover) { under++; top = cover; continue; }
        const back = st.slice(i).find(opaque) || null;
        backs.set(back, (backs.get(back) || 0) + 1);
      }
      if (!seen) continue;
      if (under === seen) { run.hidden = true; continue; }
      if (under) {
        if (!(o.scrolled && stuck(top)) && !over(top)) fault("covered", run.e, run.node.text, (len * under) / seen, { box: where(top) }, top, run);
        continue;
      }
      if (backs.size > 1) {
        const [a, b] = [...backs.entries()].sort((p, q) => q[1] - p[1]).map((p) => p[0]);
        const inner = a && b && a.contains(b) ? b : a && b && b.contains(a) ? a : b || a;
        if (look(a) !== look(b) || (inner && paint(inner).any)) fault("edge", run.e, run.node.text, (len * backs.get(b)) / seen, { box: where(inner), side: "across" }, inner, run);
      }
    }

    // ---- overlap
    const seenPair = new Set();
    const pool = live.filter((r) => !r.hidden).sort((a, b) => a.r.t - b.r.t);
    for (let i = 0; i < pool.length; i++) {
      const A = pool[i];
      for (let j = i + 1; j < pool.length && pool[j].r.t < A.r.b; j++) {
        const B = pool[j];
        if (A.node === B.node || A.r.r <= B.r.l || B.r.r <= A.r.l) continue;
        const x = meet(vis(A), vis(B));
        if (x.r - x.l < 2 || x.b - x.t < 2) continue;
        const st = stackAt((x.l + x.r) / 2, (x.t + x.b) / 2);
        if (st) {
          const ia = st.indexOf(A.e), ib = st.indexOf(B.e);
          if (ia >= 0 && ib >= 0 && st.slice(0, Math.max(ia, ib)).some(opaque)) continue; // one of them is not seen there
        }
        const key = A.node.i + ":" + B.node.i;
        if (seenPair.has(key)) continue;
        seenPair.add(key);
        fault("overlap", A.e, A.node.text, Math.min(x.r - x.l, x.b - x.t), { box: name(B.e), other: short(B.node.text) }, B.e, A);
      }
    }
  } finally {
    free.remove();
  }

  // ---- sideways
  const wide = docEl.scrollWidth - docEl.clientWidth;
  if (wide > 0) {
    const far = [];
    for (const e of body.querySelectorAll("*")) {
      if (far.length > 3) break;
      if (box(e).r > VW + 0.5 && shown(e) && clipOf(e).r > VW && !far.some((f) => f.contains(e))) far.push(e);
    }
    fault("sideways", far[0] || body, far.map((e) => name(e) + " to " + Math.round(box(e).r)).join("; "), wide, { box: "the window" });
  }
  if (modal && (box(modal).r > VW + 0.5 || box(modal).l < -0.5)) fault("sideways", modal, "", Math.max(box(modal).r - VW, -box(modal).l), { box: "the window" });

  // ---- shown
  for (const h of o.hidden) {
    for (const s of document.querySelectorAll(h.when)) {
      let n = 0, first = null;
      for (const e of h.none ? s.querySelectorAll(h.none) : [s]) {
        if (!shown(e) || !e.getClientRects().length) continue;
        const b = meet(box(e), clipOf(e));
        if (b.r - b.l >= 1 && b.b - b.t >= 1) { n++; first = first || e; }
      }
      if (n) fault("shown", first, n + " × " + (h.none || h.when), n, { box: name(s) });
    }
  }

  return { faults, used: [...used], texts: runs.length, ms: Math.round(performance.now() - t0) };
})
