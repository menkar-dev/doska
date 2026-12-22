// «Роли и права»: роли, группы и их состав, схемы прав матрицей «право × роль».
(function () {
  "use strict";
  const T = window.t;
  const { yes, askText, keyedDialog, api, say, refresh, creators, keepTyped, seenValue, resetEdit } = window.TB;
  const main = document.getElementById("main");
  if (!main.querySelector("[data-permissions]")) return;
  const url = (kind, id) => "/api/v1/" + kind + (id === undefined ? "" : "/" + encodeURIComponent(id));
  const run = (p) => p.then(() => { say(T("js.permissions.saved")); return refresh(); })
    .catch((e) => { say(e.message, true); if (e.data && e.data.code === "err.conflict.seen") return refresh(); });

  const make = (dlg, submit) => async () => { if (await keyedDialog(dlg, { submit })) { say(T("js.permissions.saved")); refresh(); } };
  creators.role = make("dlg-role", (d) => api("POST", url("roles"), d));
  creators.group = make("dlg-group", (d) => api("POST", url("groups"), d));
  creators.scheme = make("dlg-scheme", async (d) => {
    const { items } = await api("GET", url("permission-schemes"));
    const from = items.find((s) => String(s.id) === d.copy_from);
    return api("POST", url("permission-schemes"), { name: d.name, grants: from ? from.grants : {} });
  });

  // edited — тело правки: изменённые название и набор целиком и какими их видел человек (if_seen).
  function edited(f, field, sel, collect) {
    const d = {}, seen = {}, name = f.elements.name, boxes = [...f.querySelectorAll(sel)];
    if (name.value !== name.defaultValue) { d.name = name.value.trim(); seen.name = seenValue(name); }
    if (boxes.some((c) => c.checked !== c.defaultChecked)) {
      d[field] = collect(boxes, (c) => c.checked);
      seen[field] = collect(boxes, (c) => c.defaultChecked);
    }
    if (Object.keys(d).length) d.if_seen = seen;
    return d;
  }
  const membersOf = (boxes, on) => boxes.filter(on).map((c) => Number(c.value));
  const grantsOf = (boxes, on) => {
    const grants = {};
    for (const c of boxes) {
      const roles = grants[c.dataset.grant] = grants[c.dataset.grant] || [];
      if (on(c)) roles.push(c.value);
    }
    return grants;
  };

  main.addEventListener("submit", (e) => {
    const f = e.target;
    if (f.dataset.groupSave) {
      e.preventDefault();
      window.TB.run(keepTyped((x) => api("PATCH", url("groups", x.dataset.groupSave), edited(x, "members", "[data-member]", membersOf)), f), T("js.permissions.saved"));
    } else if (f.dataset.schemeSave) {
      e.preventDefault();
      window.TB.run(keepTyped((x) => api("PATCH", url("permission-schemes", x.dataset.schemeSave), edited(x, "grants", "[data-grant]", grantsOf)), f), T("js.permissions.saved"));
    }
  });

  main.addEventListener("click", async (e) => {
    const cancel = e.target.closest("button[data-perm-cancel]");
    if (cancel) {
      const det = cancel.closest("details");
      resetEdit(cancel.form);
      det.open = false;
      det.querySelector("summary").focus();
      return;
    }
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
      case "scheme-default": {
        // До вопроса: пока он открыт, страница может перечитаться.
        const seen = { default_scheme: Number(main.querySelector("[data-scheme-id][data-default]").dataset.schemeId) };
        if (await yes(T("js.permissions.confirm_default", name))) run(api("PATCH", url("permission-schemes", scheme.dataset.schemeId), { is_default: true, if_seen: seen }));
        break;
      }
    }
  });
})();
