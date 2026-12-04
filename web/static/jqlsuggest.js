// Подсказка JQL по мере набора (DOSKA-68, слайс Y2). Поле помечено data-jql-suggest;
// сервер (GET /api/jql/suggest?q=&pos=, DOSKA-67) говорит, что предложить и какой отрезок
// строки заменить: клиент ничего не угадывает, а подставляет Insert на место [from, to).
// Позиции у сервера — в символах (рунах), у DOM — в единицах UTF-16: переводим на границе.
//
// Клавиши: стрелки — выбор, Tab — вставить, Enter — искать (или вставить, если пункт
// выбран стрелкой), Esc — закрыть, Ctrl+Space — открыть. Запросы идут с задержкой, устаревший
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
    function paintError() {
      const shown = !!lastErr && (document.activeElement !== input || (lastErr.e.pos > 0 && lastErr.e.pos - 1 < lastErr.from));
      err.hidden = !shown;
      err.textContent = "";
      if (shown) input.setAttribute("aria-invalid", "true");
      else input.removeAttribute("aria-invalid");
      wrap.classList.toggle("bad", shown);
      if (!shown) { input.removeAttribute("aria-describedby"); return; }
      input.setAttribute("aria-describedby", err.id);
      const { e, q } = lastErr;
      err.append(el("span", "msg", e.pos > 0 ? T("js.jqlsuggest.err_at", e.pos, e.message) : e.message));
      if (e.pos > 0) {
        const rs = Array.from(q || "");
        const i = Math.min(e.pos - 1, rs.length);
        let j = i;
        while (j < rs.length && !/[\s(),]/.test(rs[j])) j++;
        if (j === i) j = Math.min(i + 1, rs.length);
        const code = el("code", "jql-ctx");
        code.append(rs.slice(Math.max(0, i - 24), i).join(""), el("mark", null, rs.slice(i, j).join("") || "␀"), rs.slice(j, j + 24).join(""));
        err.append(code);
      }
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
        const r = await fetch("/api/jql/suggest?q=" + encodeURIComponent(q) + "&pos=" + pos, { signal: ctl.signal, headers: { Accept: "application/json" } });
        if (!r.ok) throw new Error(String(r.status));
        res = await r.json();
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

    input.addEventListener("input", () => { mySeq++; if (ctl) ctl.abort(); schedule(DEBOUNCE_MS); });
    input.addEventListener("blur", () => {
      close();
      mySeq++;
      if (ctl) ctl.abort();
      if (lastErr && lastErr.asked !== input.value) lastErr = null; // ошибка прошлой строки не висит
      paintError();
    });
    // Каретку сдвинули (стрелки, Home/End, щелчок), строка та же: список под старое место устарел.
    const caretMoved = () => {
      if (input.value !== askQ || input.selectionStart === askSel) return;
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
        clearTimeout(timer);
        ask();
        return;
      }
      if (e.altKey || e.metaKey || e.ctrlKey) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!isOpen()) { ask(); return; }
        move(e.key === "ArrowDown" ? 1 : -1);
      } else if (e.key === "Tab" && !e.shiftKey && isOpen() && active >= 0) {
        e.preventDefault();
        accept(active);
      } else if (e.key === "Enter") {
        if (isOpen() && explicit && active >= 0) { e.preventDefault(); accept(active); return; }
        // Обычный Enter — искать: подсказка закрывается, форма уходит как раньше.
        mySeq++;
        if (ctl) ctl.abort();
        close();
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
