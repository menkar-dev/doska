// «Пользователи»: люди и агенты, роль, пароль, отключение, токены; свой пароль на странице аккаунта.
// Всё через REST /api, после изменения список перечитывается.
(function () {
  "use strict";
  const T = window.t;
  const { yes, formDialog, openDialog, api, say, refresh } = window.TB;
  const root = document.querySelector("[data-users]");
  const fail = (e) => say(e.message, true);

  if (root) {
    const dlg = (id) => document.getElementById(id);
    const create = async (id, focus, body, done) => {
      const u = await formDialog(dlg(id), { focus: "input[name=" + focus + "]", submit: (f) => api("POST", "/api/v1/users", body(f)) });
      if (u) { say(T(done, u.author)); refresh(); }
    };
    window.TB.creators.user = () => create("dlg-user", "username", (f) => {
      const b = {};
      new FormData(f).forEach((v, k) => { b[k] = k === "password" ? String(v) : String(v).trim(); });
      return b;
    }, "js.users.created");
    // Роль выдаётся вторым запросом: при его отказе агент уже заведён, поэтому диалог не держим.
    window.TB.creators.agent = async () => {
      let project = "", role = "";
      const u = await formDialog(dlg("dlg-agent"), {
        focus: "input[name=name]",
        prepare(f) { f.elements.role.disabled = true; },
        submit(f) {
          project = f.elements.project.value;
          role = f.elements.role.value;
          return api("POST", "/api/v1/users", { kind: "agent", name: f.elements.name.value.trim() });
        },
      });
      if (!u) return;
      try {
        if (project) await api("PUT", "/api/v1/projects/" + encodeURIComponent(project) + "/access/members", { subject_kind: "user", subject: String(u.id), role });
        say(T(project ? "js.users.agent_created" : "js.users.agent_blind", u.author));
      } catch (e) { say(T("js.users.agent_no_role", u.author, e.message), true); }
      refresh();
    };
    dlg("dlg-agent").addEventListener("change", (e) => {
      if (e.target.matches("[data-agent-project]")) e.target.form.elements.role.disabled = !e.target.value;
    });

    const idDlg = dlg("dlg-identities"), idRows = idDlg.querySelector("[data-identities]");
    let idUser = "";
    const idURL = () => "/api/v1/users/" + idUser + "/identities";
    const loadIdentities = async () => {
      const user = idUser, items = await api("GET", idURL());
      if (idUser !== user) return;
      idRows.textContent = "";
      for (const x of items) {
        const tr = idRows.insertRow();
        tr.insertCell().textContent = x.provider;
        tr.insertCell().textContent = x.subject;
        const act = tr.insertCell();
        if (x.provider === "builtin") continue;
        const b = document.createElement("button");
        b.type = "button";
        b.textContent = T("js.users.identity_unlink");
        b.dataset.provider = x.provider;
        b.dataset.subject = x.subject;
        act.append(b);
      }
    };
    const identities = async (user, name) => {
      const ok = await formDialog(idDlg, {
        focus: "input[name=provider]",
        prepare() {
          idUser = user;
          idRows.textContent = "";
          idDlg.querySelector("[data-identities-title]").textContent = T("js.users.identities_of", name);
          loadIdentities().catch(fail);
        },
        submit(f) { return api("POST", idURL(), { provider: f.elements.provider.value.trim(), subject: f.elements.subject.value }); },
      });
      if (ok) say(T("js.users.identity_linked", name));
    };
    idRows.addEventListener("click", async (e) => {
      const b = e.target.closest("button[data-provider]");
      if (!b || !(await yes(T("js.users.identity_confirm_unlink", b.dataset.provider, b.dataset.subject), { danger: true }))) return;
      api("DELETE", idURL() + "?" + new URLSearchParams({ provider: b.dataset.provider, subject: b.dataset.subject }))
        .then(() => { say(T("js.users.identity_unlinked")); return loadIdentities(); }).catch(fail);
    });

    const main = document.getElementById("main");
    const patch = (row, body, msg) => api("PATCH", "/api/v1/users/" + row.dataset.user, body).then(() => say(msg)).catch(fail).then(refresh);
    main.addEventListener("change", async (e) => {
      const row = e.target.closest("tr[data-user]"), sel = e.target;
      if (!row || !sel.matches("[data-role]")) return;
      if (sel.value === "admin" && "agent" in sel.dataset) {
        const ok = await yes(T("js.users.confirm_agent_admin", row.dataset.login), { danger: true });
        if (ok) { patch(row, { role: "admin" }, T("js.users.saved")); return; }
        // Пока диалог открыт, автообновление могло заменить строку, сохранив в ней выбранное.
        const live = main.querySelector('tr[data-user="' + row.dataset.user + '"] [data-role]');
        if (live) { live.value = "member"; live.focus(); }
        return;
      }
      patch(row, { role: sel.value }, T("js.users.saved"));
    });
    main.addEventListener("click", async (e) => {
      const b = e.target.closest("button[data-act]");
      const row = e.target.closest("tr[data-user]");
      if (!b || !row) return;
      const name = row.dataset.login;
      if (b.dataset.act === "tokens") {
        const d = dlg("dlg-tokens");
        d.querySelector("[data-tokens-title]").textContent = T("js.users.tokens_of", name);
        openDialog(d, "[data-token-new]");
        window.TB.loadTokens(d.querySelector("[data-tokens]"), row.dataset.user);
      } else if (b.dataset.act === "identities") {
        identities(row.dataset.user, name);
      } else if (b.dataset.act === "reset") {
        const d = dlg("dlg-pw");
        const ok = await formDialog(d, {
          focus: "input[name=password]",
          prepare() { d.querySelector("[data-pw-title]").textContent = T("js.users.reset_title", name); },
          submit(f) { return api("POST", "/api/v1/users/" + row.dataset.user + "/password", { password: f.elements.password.value }); },
        });
        if (ok) { say(T("js.users.password_reset", name)); refresh(); }
      } else if (b.dataset.act === "demote") {
        if (await yes(T("js.users.confirm_demote", name), { danger: true })) patch(row, { role: "member" }, T("js.users.saved"));
      } else if (b.dataset.act === "toggle") {
        const disable = b.dataset.disabled !== "true";
        if (disable && !(await yes(T("js.users.confirm_disable", name), { danger: true }))) return;
        patch(row, { disabled: disable }, T("js.users.saved"));
      }
    });
  }

  const acc = document.querySelector("[data-account-pw]");
  if (acc) {
    document.addEventListener("submit", async (e) => {
      const f = e.target.closest("[data-account-pw]");
      if (!f) return;
      e.preventDefault();
      const err = f.querySelector("[data-dialog-err]");
      err.hidden = true;
      if (f.elements.password.value !== f.elements.repeat.value) {
        err.textContent = T("js.users.mismatch");
        err.hidden = false;
        return;
      }
      try {
        await api("POST", "/api/v1/account/password", { current: f.elements.current.value, password: f.elements.password.value });
        location.href = "/login";
      } catch (x) { err.textContent = x.message; err.hidden = false; }
    });
  }
})();
