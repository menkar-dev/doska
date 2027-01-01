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
    // an admin needs a longer password
    const newUser = document.querySelector("#dlg-user form");
    if (newUser) {
      newUser.elements.role.addEventListener("change", () => {
        newUser.elements.password.minLength = newUser.elements.role.value === "admin" ? 12 : 8;
      });
      newUser.addEventListener("reset", () => { newUser.elements.password.minLength = 8; });
    }
    window.TB.creators.user = () => create("dlg-user", "username", (f) => {
      const b = {};
      new FormData(f).forEach((v, k) => { b[k] = k === "password" ? String(v) : String(v).trim(); });
      return b;
    }, "js.users.created");
    // the agent exists even if the second request fails: do not keep the dialog
    window.TB.creators.agent = async () => {
      let project = "", role = "";
      const u = await formDialog(dlg("dlg-agent"), {
        focus: "input[name=name]",
        prepare(f) { f.elements.role.disabled = true; },
        submit(f) {
          project = f.elements.project.value;
          role = f.elements.role.value;
          return api("POST", "/api/v1/users", { kind: "agent", name: f.elements.name.value.trim(), display_name: f.elements.display_name.value.trim(), agent_role: f.elements.agent_role.value.trim() });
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

    const picked = () => [...document.querySelectorAll("[data-users] [data-pick]:checked")].map((c) => c.closest("tr"));
    const pickChanged = () => {
      const none = !picked().length;
      document.querySelectorAll("[data-cleanup]").forEach((b) => { b.disabled = none; });
    };
    const idleFilter = () => {
      const min = document.querySelector("[data-idle-filter]").value;
      document.querySelectorAll("[data-users] tr[data-idle]").forEach((tr) => {
        const idle = Number(tr.dataset.idle);
        tr.hidden = min !== "" && idle >= 0 && idle < Number(min);
        if (tr.hidden) tr.querySelector("[data-pick]").checked = false;
      });
      pickChanged();
    };
    const cleanupDlg = dlg("dlg-cleanup");
    let repreview = () => {};
    const cleanup = async (action) => {
      const rows = picked(), ids = rows.map((r) => Number(r.dataset.user));
      if (!ids.length) return;
      const into = cleanupDlg.querySelector("select[name=into]"), apply = cleanupDlg.querySelector("[data-apply]");
      const body = (dry) => Object.assign({ action, ids, dry_run: dry }, action === "merge" ? { into: Number(into.value) } : {});
      const preview = async () => {
        apply.disabled = true;
        const tbody = cleanupDlg.querySelector("[data-preview]");
        tbody.textContent = "";
        const plan = await api("POST", "/api/v1/agents/cleanup", body(true));
        for (const x of plan.items) {
          const tr = tbody.insertRow();
          const change = x.blocked.length ? x.blocked : [
            action === "merge" ? T("js.users.will_alias", plan.into) : T("js.users.will_delete"),
            ...(x.projects && x.projects.length ? [T("js.users.will_lose_roles", x.projects.join(", "))] : []),
            ...(x.groups ? [T("js.users.will_lose_groups", x.groups)] : []),
            ...(x.aliases && x.aliases.length ? [T("js.users.will_affect_aliases", x.aliases.join(", "))] : []),
          ];
          for (const v of [x.name, x.entries, x.open_tasks, x.tokens, change.join("; ")]) tr.insertCell().textContent = v;
          if (x.blocked.length) tr.dataset.blocked = "";
        }
        apply.disabled = !!tbody.querySelector("[data-blocked]");
      };
      repreview = () => preview().catch(fail);
      const ok = await formDialog(cleanupDlg, {
        focus: action === "merge" ? "select[name=into]" : "[data-dialog-close]",
        prepare() {
          cleanupDlg.querySelector("[data-cleanup-title]").textContent = T("js.users." + action + "_title", rows.length);
          cleanupDlg.querySelector("[data-cleanup-note]").textContent = T("js.users." + action + "_note");
          cleanupDlg.querySelector("[data-into]").hidden = action !== "merge";
          into.textContent = "";
          if (action === "merge") {
            document.querySelectorAll("#agents .body > .perm-scroll tr[data-user]").forEach((tr) => {
              if (!ids.includes(Number(tr.dataset.user))) into.add(new Option(tr.dataset.login, tr.dataset.user));
            });
          }
          preview().catch(fail);
        },
        submit() { return api("POST", "/api/v1/agents/cleanup", body(false)); },
      });
      if (ok) { say(T("js.users.cleaned")); refresh(); }
    };
    cleanupDlg.querySelector("select[name=into]").addEventListener("change", () => repreview());

    const main = document.getElementById("main");
    const patch = (row, body, msg) => api("PATCH", "/api/v1/users/" + row.dataset.user, body).then(() => say(msg)).catch(fail).then(refresh);
    main.addEventListener("change", async (e) => {
      const row = e.target.closest("tr[data-user]"), sel = e.target;
      if (row && sel.matches("[data-pool-role]")) {
        api("PUT", "/api/v1/agents/" + row.dataset.user + "/role", { agent_role: sel.value.trim() })
          .then(() => say(T("js.users.saved"))).catch(fail).then(refresh);
        return;
      }
      if (sel.matches("[data-pick]")) { pickChanged(); return; }
      if (!row || !sel.matches("[data-role]")) return;
      if (sel.value === "admin" && "agent" in sel.dataset) {
        const ok = await yes(T("js.users.confirm_agent_admin", row.dataset.login), { danger: true });
        if (ok) { patch(row, { role: "admin" }, T("js.users.saved")); return; }
        // auto-refresh may have replaced the row while the dialog was open
        const live = main.querySelector('tr[data-user="' + row.dataset.user + '"] [data-role]');
        if (live) { live.value = "member"; live.focus(); }
        return;
      }
      patch(row, { role: sel.value }, T("js.users.saved"));
    });
    main.addEventListener("input", (e) => { if (e.target.matches("[data-idle-filter]")) idleFilter(); });
    main.addEventListener("submit", (e) => {
      const f = e.target.closest("[data-lease]");
      if (!f) return;
      e.preventDefault();
      api("PUT", "/api/v1/agents/settings", { lease_minutes: Number(f.elements.lease_minutes.value) })
        .then(() => say(T("js.users.saved"))).catch(fail).then(refresh);
    });
    main.addEventListener("click", async (e) => {
      const c = e.target.closest("button[data-cleanup]");
      if (c) { cleanup(c.dataset.cleanup).catch(fail); return; }
      const b = e.target.closest("button[data-act]");
      const row = e.target.closest("tr[data-user]");
      if (!b || !row) return;
      const name = row.dataset.login;
      if (b.dataset.act === "tokens") {
        const d = dlg("dlg-tokens");
        d.querySelector("[data-tokens-title]").textContent = T("js.users.tokens_of", name);
        openDialog(d, "[data-token-new]");
        window.TB.loadTokens(d.querySelector("[data-tokens]"), row.dataset.user);
      } else if (b.dataset.act === "rename") {
        const d = dlg("dlg-name"), id = row.dataset.user, shown = row.dataset.name, sig = row.dataset.sig;
        const ok = await formDialog(d, {
          focus: "input[name=name]",
          prepare(f) {
            d.querySelector("[data-name-title]").textContent = T("js.users.rename_title", sig);
            f.elements.name.value = shown;
            f.elements.name.placeholder = sig;
          },
          submit(f) { return api("PATCH", "/api/v1/users/" + id, { name: f.elements.name.value.trim() }); },
        });
        if (ok) { say(T("js.users.saved")); refresh(); }
      } else if (b.dataset.act === "identities") {
        identities(row.dataset.user, name);
      } else if (b.dataset.act === "reset") {
        const d = dlg("dlg-pw");
        const ok = await formDialog(d, {
          focus: "input[name=password]",
          prepare() {
            d.querySelector("[data-pw-title]").textContent = T("js.users.reset_title", name);
            d.querySelector("input[name=password]").minLength = Number(row.dataset.minpw);
          },
          submit(f) { return api("POST", "/api/v1/users/" + row.dataset.user + "/password", { password: f.elements.password.value, revoke_tokens: f.elements.revoke_tokens.checked }); },
        });
        if (ok) { say(T("js.users.password_reset", name)); refresh(); }
      } else if (b.dataset.act === "reset-second") {
        if (await yes(T("js.users.confirm_reset_second", name), { danger: true }))
          api("DELETE", "/api/v1/users/" + row.dataset.user + "/second-step").then(() => { say(T("js.users.second_reset", name)); refresh(); }).catch(fail);
      } else if (b.dataset.act === "demote") {
        if (await yes(T("js.users.confirm_demote", name), { danger: true })) patch(row, { role: "member" }, T("js.users.saved"));
      } else if (b.dataset.act === "release") {
        api("POST", "/api/v1/agents/release", { name }).then(() => say(T("js.users.released", name))).catch(fail).then(refresh);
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
        await api("POST", "/api/v1/account/password", { current: f.elements.current.value, password: f.elements.password.value,
          revoke_tokens: f.elements.revoke_tokens ? f.elements.revoke_tokens.checked : true });
        location.href = "/login";
      } catch (x) { err.textContent = x.message; err.hidden = false; }
    });
  }
})();
