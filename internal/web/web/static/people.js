// перечитывается только эта секция: в остальных может быть несохранённое
(function () {
  "use strict";
  const T = window.t;
  const { api, say, formDialog } = window.TB;
  // слушатели — на main
  const section = () => document.querySelector("[data-people]");
  if (!section()) return;
  const main = document.getElementById("main");
  const base = "/api/v1/projects/" + encodeURIComponent(section().dataset.people) + "/access/";

  async function reload() {
    const r = await TBErr.fetch(location.pathname, { cache: "no-store" });
    if (r.status === 403 || r.status === 404) { location.href = "/"; return; } // снял права с себя
    if (!r.ok) throw new Error(TBErr.text(r));
    const fresh = new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-people]");
    if (fresh && section()) section().innerHTML = fresh.innerHTML;
  }
  // строго по очереди: следующая сверяется с тем, что поставила предыдущая
  let last = Promise.resolve();
  // Nothing is saved until the effect is shown; the server refuses with 409 if it has changed by then.
  async function apply(path, body, always) {
    const p = await api("PUT", base + path, Object.assign({ dry_run: true }, body));
    if ((p.changes.length || always) && !await confirmRights(p.changes, always)) return;
    await api("PUT", base + path, Object.assign({ if_preview: p.preview }, body));
    say(T("js.people.saved"));
  }
  const save = (path, body, always) => last = last.then(() => apply(path, body, always))
    .catch((e) => say(e.message, true)).then(reload).catch((e) => say(e.message, true));
  // seen — роль на странице; снятие идёт без неё: лишнего доступа не даёт
  const setRole = (kind, subject, role, seen, always) => save("members", Object.assign({ subject_kind: kind, subject, role }, seen === undefined ? {} : { if_seen: { role: seen } }), always);

  const el = (tag, cls, text) => {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  async function confirmRights(changes, removal) {
    const d = document.getElementById("dlg-rights"), list = d.querySelector("[data-rights]");
    const names = (xs) => xs.map((p) => d.querySelector('[data-perm="' + p + '"]').textContent).join(", ");
    list.textContent = "";
    if (removal) list.append(el("p", "", removal));
    for (const c of changes) {
      const box = el("div", "rights-who");
      box.append(el("b", "", c.label), el("span", "muted", c.name && c.name !== c.label ? " " + c.name : ""));
      for (const [key, cls] of [["gained", "up"], ["lost", "down"], ["own_gained", "up"], ["own_lost", "down"], ["author_gained", "up"], ["author_lost", "down"]]) {
        if (c[key]) box.append(el("p", cls, T("js.people.rights_" + key, names(c[key]))));
      }
      list.append(box);
    }
    if (!changes.length) list.append(el("p", "muted", T("js.people.rights_none")));
    return await formDialog(d, { focus: "[data-dialog-close]", submit: async () => true }) === true;
  }
  // выбранное становится прежним сразу: стрелками роль меняют быстрее, чем приходит ответ
  function was(sel) {
    const old = [...sel.options].find((o) => o.defaultSelected), now = sel.selectedOptions[0];
    old.defaultSelected = false;
    now.defaultSelected = now.selected = true;
    return old.value;
  }

  main.addEventListener("change", (e) => {
    const row = e.target.closest("tr[data-subject]");
    if (row && e.target.matches("[data-member-role]")) setRole(row.dataset.kind, row.dataset.subject, e.target.value, was(e.target));
    else if (e.target.matches("[data-project-scheme]")) save("scheme", { scheme: Number(e.target.value), if_seen: { scheme: Number(was(e.target)) } });
  });
  main.addEventListener("click", (e) => {
    const row = e.target.closest("[data-member-remove]") && e.target.closest("tr[data-subject]");
    if (row) setRole(row.dataset.kind, row.dataset.subject, "", undefined, T("js.people.confirm_remove", row.dataset.label));
  });
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("[data-member-add]");
    if (!f) return;
    e.preventDefault();
    const v = f.elements.subject.value, i = v.indexOf(":");
    setRole(v.slice(0, i), v.slice(i + 1), f.elements.role.value, "");
  });
})();
