// «Участники» в настройках проекта: роль, добавление, снятие, схема прав. После правки перечитывается
// только эта секция: в остальных может быть несохранённое.
(function () {
  "use strict";
  const T = window.t;
  const { yes, api, say } = window.TB;
  const sec = document.querySelector("[data-people]");
  if (!sec) return;
  const base = "/api/v1/projects/" + encodeURIComponent(sec.dataset.people) + "/access/";

  async function reload() {
    const r = await fetch(location.pathname, { cache: "no-store" });
    if (!r.ok) { location.href = "/"; return; } // снял права с себя
    const fresh = new DOMParser().parseFromString(await r.text(), "text/html").querySelector("[data-people]");
    if (fresh) sec.innerHTML = fresh.innerHTML;
  }
  const save = (path, body) => api("PUT", base + path, body)
    .then(() => say(T("js.people.saved"))).catch((e) => say(e.message, true)).then(reload);
  const setRole = (kind, subject, role) => save("members", { subject_kind: kind, subject, role });

  sec.addEventListener("change", (e) => {
    const row = e.target.closest("tr[data-subject]");
    if (row && e.target.matches("[data-member-role]")) setRole(row.dataset.kind, row.dataset.subject, e.target.value);
    else if (e.target.matches("[data-project-scheme]")) save("scheme", { scheme: Number(e.target.value) });
  });
  sec.addEventListener("click", async (e) => {
    const row = e.target.closest("[data-member-remove]") && e.target.closest("tr[data-subject]");
    if (row && await yes(T("js.people.confirm_remove", row.dataset.label), { danger: true })) setRole(row.dataset.kind, row.dataset.subject, "");
  });
  sec.addEventListener("submit", (e) => {
    const f = e.target.closest("[data-member-add]");
    if (!f) return;
    e.preventDefault();
    const v = f.elements.subject.value, i = v.indexOf(":");
    setRole(v.slice(0, i), v.slice(i + 1), f.elements.role.value);
  });
})();
