// Подсказка JQL по мере набора. Поле помечено data-jql-suggest; сервер говорит, что предложить и
// какой отрезок заменить, клиент только подставляет Insert на место [from, to). Позиции у сервера —
// в рунах, у DOM — в единицах UTF-16: переводим на границе. Запросы идут с задержкой, устаревший
// запрос отменяется (AbortController), устаревший ответ отбрасывается по номеру.
(function () {
  "use strict";
  const T = window.t;
  const DEBOUNCE_MS = 150;
  let seqId = 0;

  // Позиция в символах <-> индекс в строке UTF-16.
  const toRunes = (s, u) => Array.from(s.slice(0, u)).length;
  const toUnits = (s, n) => Array.from(s).slice(0, n).join("").length;

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  const CHECK_MS = 1500;
  const boxes = new WeakMap(); // поле -> всплывающее сообщение об ошибке
  let shownBox = null;         // закреплённое сообщение: { wrap, unpin }; одно на страницу
  let forced = null;           // поле, где нажали Enter или взяли вариант: проверить, даже если не менялось

  async function askServer(q, pos, signal) {
    const r = await TBErr.fetch("/api/v1/jql/suggest?q=" + encodeURIComponent(q) + "&pos=" + pos, { signal, headers: { Accept: "application/json" } });
    if (!r.ok) { const x = new Error(String(r.status)); x.status = r.status; throw x; }
    return r.json();
  }

  // fill — текст ошибки, место в запросе и варианты (кнопками, если есть pick).
  function fill(box, e, q, pick) {
    box.textContent = "";
    const msg = el("span", "msg", e.pos > 0 ? T("js.jqlsuggest.err_at", e.pos, e.message) : e.message);
    msg.id = box.id + "-msg";
    box.append(msg);
    if (e.pos > 0) {
      const rs = Array.from(q || "");
      const i = Math.min(e.pos - 1, rs.length);
      let j = i;
      while (j < rs.length && !/[\s(),]/.test(rs[j])) j++;
      if (j === i) j = Math.min(i + 1, rs.length);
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

  // Стрелки ходят по вариантам, Esc закрывает; Enter на кнопке — её щелчок.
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

  // checkField — поле вне форм поиска (диалог сохранения фильтра): false — ошибка показана под полем.
  async function checkField(field, retry) {
    const q = field.value;
    if (!q.trim()) return true;
    let res;
    try {
      res = await askServer(q, 0, AbortSignal.timeout(CHECK_MS));
    } catch (e) {
      if (e.status === 0) throw e; // нет связи — это и скажет диалог
      return true;                 // долго или отказ: решит сама запись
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

  // Отправка формы с запросом: сперва проверка. Ошибка — страница остаётся; долгий ответ — как обычно.
  const state = new WeakMap(); // форма -> { busy, shown }: ключи проверяемых и показанных значений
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
    if (st.busy === key || (!enter && !e.submitter && st.shown === key)) return; // change следом за Enter
    st.busy = key;
    check(form, asked, key, st, enter || (e.submitter && asked[0]));
  });

  async function alive() {
    try {
      await TBErr.fetch("/api/v1/ping", { signal: AbortSignal.timeout(CHECK_MS) });
      return true;
    } catch (e) {
      return e.status !== 0; // медленная доска — не потеря связи
    }
  }

  async function check(form, asked, key, st, urgent) {
    let answers = [];
    try {
      const signal = AbortSignal.timeout(CHECK_MS);
      answers = await Promise.all(asked.map((i) => askServer(i.value, 0, signal)));
    } catch (e) {
      // Нет связи — переход увёл бы на страницу браузера. Долгий ответ живой доски — отправляем как обычно.
      if (e.status === 0 || (!e.status && !await alive())) { st.busy = ""; return; }
    }
    if (st.busy !== key) return;
    st.busy = "";
    if (asked.map((i) => i.value).join("\n") !== key) return; // набрали дальше
    const bad = answers.findIndex((r) => r.error);
    if (bad < 0) { HTMLFormElement.prototype.submit.call(form); return; }
    st.shown = key;
    const field = asked[bad];
    boxes.get(field).show(answers[bad].error, field.value, !!urgent || document.activeElement === field, () => { st.shown = ""; });
  }

  // Страницы перечитываются целиком (автообновление #main заменяет разметку): новые поля
  // подхватываем наблюдателем, а не однократным обходом.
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
    // Класс yt-pop у открытого списка — ради общих стилей списка выбора. Автообновление страницы
    // он не блокирует: список открыт только при фокусе в поле, а это ловит typing() в app.js.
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
    let active = -1;     // подсвеченный пункт
    let explicit = false; // выбран стрелкой/мышью: Enter вставляет, а не ищет
    let timer = 0;
    let ctl = null;
    let mySeq = 0;
    let lastErr = null;
    let lastFrom = 0;
    let askQ = null;     // строка и каретка (UTF-16) последнего запроса
    let askSel = 0;
    let shownQ = null;   // для какой строки и каретки нарисован список
    let shownSel = 0;
    let pinned = null;   // ошибка отправленного запроса: держится, пока не исправят или не закроют
    const described = input.getAttribute("aria-describedby"); // сообщение сервера под полем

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
      input.setAttribute("aria-expanded", open ? "true" : "false");
      mark();
    }

    function groupHead(text) {
      const g = el("div", "grp", text);
      g.setAttribute("role", "presentation");
      return g;
    }

    // Ошибку разбора показываем, когда она позади набираемого слова (или поле потеряло фокус):
    // «status = » посреди набора ошибкой не считается.
    function showError(res) {
      lastErr = res && res.error ? { e: res.error, from: lastFrom, q: res.q, asked: askQ } : null;
      paintError();
    }
    // later — щелчок мимо: следом поле шлёт change, и сообщение открылось бы снова.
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
    function show(e, q, focus, done) {
      if (shownBox) shownBox.unpin();
      close();
      mySeq++;
      if (ctl) ctl.abort();
      const server = document.querySelector('.jql-problem[data-jql-problem="' + input.name + '"]');
      if (server) server.remove();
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
    boxes.set(input, { show });
    boxKeys(err, input, () => unpin());

    function paintError() {
      if (pinned) {
        err.hidden = false;
        wrap.classList.add("bad");
        input.setAttribute("aria-invalid", "true");
        input.setAttribute("aria-describedby", err.id + "-msg");
        if (pinned.drawn) return; // перерисовка (уход фокуса) сняла бы фокус с кнопки варианта
        pinned.drawn = true;
        fill(err, pinned.e, pinned.q, (fixed) => {
          unpin();
          input.value = fixed;
          forced = input;
          input.form.requestSubmit();
        });
        return;
      }
      const shown = !!lastErr && (document.activeElement !== input || (lastErr.e.pos > 0 && lastErr.e.pos - 1 < lastErr.from));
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
      if (me !== mySeq || input.value !== q) return; // пока ждали, строку набрали дальше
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
      // Список нарисован для другой строки или каретки (набрали дальше, пока ждали ответ):
      // from/to устарели, вставка испортила бы запрос — просим свежий список.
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
      close();
      ask(); // дальше по грамматике: после поля — оператор, после оператора — значения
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
      if (lastErr && lastErr.asked !== input.value) lastErr = null; // ошибка прошлой строки не висит
      paintError();
    });
    // Каретку сдвинули (стрелки, Home/End, щелчок), строка та же: список под старое место устарел.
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
        // Отправляем сами: на доске два поля в форме, и браузер по Enter её не отправляет.
        e.preventDefault();
        forced = input;
        input.form.requestSubmit();
      } else if (e.key === "Escape" && isOpen()) {
        e.preventDefault();
        e.stopPropagation();
        mySeq++;
        if (ctl) ctl.abort();
        close();
      } else if (e.key === "Escape") {
        // Список закрыт, но запрос мог уйти: отменяем, страница обрабатывает Esc как прежде.
        mySeq++;
        if (ctl) ctl.abort();
        clearTimeout(timer);
      }
    });
    // Мышь: mousedown не отбирает фокус у поля, click вставляет; наведение меняет только подсветку
    // (Enter остаётся «искать», пока пункт не выбран стрелкой).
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
