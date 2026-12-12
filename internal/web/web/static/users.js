// «Пользователи»: заведение, роль, сброс пароля, отключение, участники проектов; свой пароль.
// Всё через REST /api, после изменения страница перечитывается.
(function () {
  "use strict";
  const T = window.t;
  const { yes, formDialog, api, say } = window.TB;
  const root = document.querySelector("[data-users]");
  const fail = (e) => say(e.message, true);

  if (root) {
    const dlg = (id) => document.getElementById(id);
    window.TB.creators.user = async () => {
      const u = await formDialog(dlg("dlg-user"), {
        focus: "input[name=username]",
        submit(f) {
          const b = {};
          new FormData(f).forEach((v, k) => { b[k] = k === "password" ? String(v) : String(v).trim(); });
          return api("POST", "/api/v1/users", b);
        },
      });
      if (u) { say(T("js.users.created", u.username)); location.reload(); }
    };
    root.addEventListener("change", async (e) => {
      const row = e.target.closest("tr[data-user]");
      if (row && e.target.matches("[data-role]")) {
        try { await api("PATCH", "/api/v1/users/" + row.dataset.user, { role: e.target.value }); say(T("js.users.saved")); }
        catch (x) { fail(x); location.reload(); }
        return;
      }
      const m = e.target.closest("[data-member]");
      if (m && e.target.matches("[data-mrole]")) {
        const project = m.closest("[data-project]").dataset.project;
        try { await api("PUT", "/api/v1/projects/" + encodeURIComponent(project) + "/members", { user_id: Number(m.dataset.member), role: e.target.value }); location.reload(); }
        catch (x) { fail(x); }
      }
    });
    root.addEventListener("submit", async (e) => {
      const f = e.target.closest("[data-add-member]");
      if (!f) return;
      e.preventDefault();
      const project = f.closest("[data-project]").dataset.project;
      try { await api("PUT", "/api/v1/projects/" + encodeURIComponent(project) + "/members", { user_id: Number(f.elements.user_id.value), role: f.elements.role.value }); location.reload(); }
      catch (x) { fail(x); }
    });
    root.addEventListener("click", async (e) => {
      const b = e.target.closest("button[data-act]");
      const row = e.target.closest("tr[data-user]");
      if (!b || !row) return;
      const name = row.dataset.username;
      if (b.dataset.act === "reset") {
        const d = dlg("dlg-pw");
        const ok = await formDialog(d, {
          focus: "input[name=password]",
          prepare() { d.querySelector("[data-pw-title]").textContent = T("js.users.reset_title", name); },
          submit(f) { return api("POST", "/api/v1/users/" + row.dataset.user + "/password", { password: f.elements.password.value }); },
        });
        if (ok) say(T("js.users.password_reset", name));
      } else if (b.dataset.act === "toggle") {
        const disable = b.dataset.disabled !== "true";
        if (disable && !(await yes(T("js.users.confirm_disable", name), { danger: true }))) return;
        try { await api("PATCH", "/api/v1/users/" + row.dataset.user, { disabled: disable }); location.reload(); }
        catch (x) { fail(x); }
      }
    });
  }

  const acc = document.querySelector("[data-account-pw]");
  if (acc) {
    acc.addEventListener("submit", async (e) => {
      e.preventDefault();
      const err = acc.querySelector("[data-dialog-err]");
      err.hidden = true;
      if (acc.elements.password.value !== acc.elements.repeat.value) {
        err.textContent = T("js.users.mismatch");
        err.hidden = false;
        return;
      }
      try {
        await api("POST", "/api/v1/account/password", { current: acc.elements.current.value, password: acc.elements.password.value });
        location.href = "/login";
      } catch (x) { err.textContent = x.message; err.hidden = false; }
    });
  }
})();
