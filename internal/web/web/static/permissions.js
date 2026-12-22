// «Роли и права»: роли, группы и их состав, схемы прав матрицей «право × роль».
(function () {
  "use strict";
  const T = window.t;
  const { yes, askText, keyedDialog, api, say, refresh, creators } = window.TB;
  const main = document.getElementById("main");
  if (!main.querySelector("[data-permissions]")) return;
  const url = (kind, id) => "/api/v1/" + kind + (id === undefined ? "" : "/" + encodeURIComponent(id));
  const run = (p) => p.then(() => { say(T("js.permissions.saved")); return refresh(); }).catch((e) => say(e.message, true));

  const make = (dlg, submit) => async () => { if (await keyedDialog(dlg, { submit })) { say(T("js.permissions.saved")); refresh(); } };
  creators.role = make("dlg-role", (d) => api("POST", url("roles"), d));
  creators.group = make("dlg-group", (d) => api("POST", url("groups"), d));
  creators.scheme = make("dlg-scheme", async (d) => {
    const { items } = await api("GET", url("permission-schemes"));
    const from = items.find((s) => String(s.id) === d.copy_from);
    return api("POST", url("permission-schemes"), { name: d.name, grants: from ? from.grants : {} });
  });

  main.addEventListener("submit", (e) => {
    const f = e.target, name = f.elements.name && f.elements.name.value.trim();
    if (f.dataset.groupSave) {
      e.preventDefault();
      const members = [...f.querySelectorAll("[data-member]:checked")].map((c) => Number(c.value));
      run(api("PATCH", url("groups", f.dataset.groupSave), { name, members }));
    } else if (f.dataset.schemeSave) {
      e.preventDefault();
      const grants = {};
      f.querySelectorAll("[data-grant]").forEach((c) => {
        const roles = grants[c.dataset.grant] = grants[c.dataset.grant] || [];
        if (c.checked) roles.push(c.value);
      });
      run(api("PATCH", url("permission-schemes", f.dataset.schemeSave), { name, grants }));
    }
  });

  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-do]");
    if (!b) return;
    const role = b.closest("[data-role-key]"), group = b.closest("[data-group-key]"), scheme = b.closest("[data-scheme-id]");
    const name = (role || group || scheme).dataset.name;
    const sure = () => yes(T("js.permissions.confirm_delete", name), { danger: true });
    switch (b.dataset.do) {
      case "role-rename": {
        const v = await askText(T("js.permissions.rename", name), name);
        if (v !== null && v.trim() && v.trim() !== name) run(api("PATCH", url("roles", role.dataset.roleKey), { name: v.trim() }));
        break;
      }
      case "role-delete": if (await sure()) run(api("DELETE", url("roles", role.dataset.roleKey))); break;
      case "group-delete": if (await sure()) run(api("DELETE", url("groups", group.dataset.groupKey))); break;
      case "scheme-delete": if (await sure()) run(api("DELETE", url("permission-schemes", scheme.dataset.schemeId))); break;
      case "scheme-default":
        if (await yes(T("js.permissions.confirm_default", name))) run(api("PATCH", url("permission-schemes", scheme.dataset.schemeId), { is_default: true }));
        break;
    }
  });
})();
