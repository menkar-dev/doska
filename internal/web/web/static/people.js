// «Участники» в настройках проекта: роль, добавление, снятие, схема прав. После правки перечитывается
// только эта секция: в остальных может быть несохранённое.
(function () {
  "use strict";
  const T = window.t;
  const { yes, api, say } = window.TB;
  // refresh подменяет содержимое #main: секцию ищем каждый раз, слушатели — на main.
  const section = () => document.querySelector("[data-people]");
  if (!section()) return;
  const main = document.getElementById("main");
  const base = "/api/v1/projects/" + encodeURIComponent(section().dataset.people) + "/access/";

  async function reload() {
    const r = await TBErr.fetch(location.pathname, { cache: "no-store" });
    if (r.status === 403) { location.reload(); return; } // снял права с себя: страница скажет это сама
    if (!r.ok) throw new Error(TBErr.text(r));
    const fresh = new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-people]");
    if (fresh && section()) section().innerHTML = fresh.innerHTML;
  }
  // Записи — строго по очереди: следующая сверяется с тем, что поставила предыдущая.
  let last = Promise.resolve();
  const save = (path, body) => last = last.then(() => api("PUT", base + path, body))
    .then(() => say(T("js.people.saved"))).catch((e) => say(e.message, true)).then(reload).catch((e) => say(e.message, true));
  // seen — роль на странице (пустая — в проекте не был). Снятие идёт без неё: лишнего доступа оно не даёт.
  const setRole = (kind, subject, role, seen) => save("members", Object.assign({ subject_kind: kind, subject, role }, seen === undefined ? {} : { if_seen: { role: seen } }));
  // was — что было выбрано до правки; выбранное становится прежним сразу: стрелками роль меняют быстрее, чем придёт ответ.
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
  main.addEventListener("click", async (e) => {
    const row = e.target.closest("[data-member-remove]") && e.target.closest("tr[data-subject]");
    if (row && await yes(T("js.people.confirm_remove", row.dataset.label), { danger: true })) setRole(row.dataset.kind, row.dataset.subject, "");
  });
  main.addEventListener("submit", (e) => {
    const f = e.target.closest("[data-member-add]");
    if (!f) return;
    e.preventDefault();
    const v = f.elements.subject.value, i = v.indexOf(":");
    setRole(v.slice(0, i), v.slice(i + 1), f.elements.role.value, "");
  });
})();
