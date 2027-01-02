// The whole token is only in the issuing response and lives in the dialog while it is open.
(function () {
  "use strict";
  const T = window.t;
  const { api, yes, say, formDialog, openDialog } = window.TB;
  const once = document.getElementById("dlg-token-once");
  if (!once) return;
  const out = once.querySelector("[data-token-once]");
  const wipe = () => { out.textContent = ""; };
  once.addEventListener("submit", wipe); // close fires later than the closing itself
  once.addEventListener("close", wipe);
  window.addEventListener("pagehide", wipe);

  const day = (s) => new Date(s).toLocaleDateString(document.documentElement.lang, { day: "numeric", month: "short", year: "numeric" });
  const cell = (tr, text, cls) => { const td = tr.insertCell(); td.textContent = text; if (cls) td.className = cls; return td; };
  const stateOf = (t) => (t.revoked_at ? T("js.tokens.revoked", day(t.revoked_at))
    : t.expires_at && new Date(t.expires_at) <= new Date() ? T("js.tokens.expired") : T("js.tokens.live"));

  async function load(box) {
    const list = box.querySelector("[data-tokens-list]"), user = box.dataset.user;
    const { items } = await api("GET", "/api/v1/users/" + user + "/tokens");
    if (box.dataset.user !== user) return;
    list.textContent = "";
    if (!items || !items.length) {
      const p = document.createElement("p");
      p.className = "muted";
      p.textContent = T("js.tokens.none");
      list.append(p);
      return;
    }
    const table = document.createElement("table");
    table.className = "set-table";
    const head = table.createTHead().insertRow();
    ["name", "prefix", "created", "used", "expires", "state", ""].forEach((k) => {
      const th = document.createElement("th");
      if (k) th.textContent = T("js.tokens.th_" + k);
      head.append(th);
    });
    const body = table.createTBody();
    items.forEach((t) => {
      const tr = body.insertRow();
      tr.dataset.token = t.id;
      if (t.revoked_at) tr.className = "archived";
      cell(tr, t.name);
      cell(tr, "").append(Object.assign(document.createElement("code"), { textContent: t.prefix + "…" }));
      cell(tr, day(t.created_at));
      cell(tr, t.last_used_at ? day(t.last_used_at) : T("js.tokens.unused"));
      cell(tr, t.expires_at ? day(t.expires_at) : "—");
      cell(tr, stateOf(t));
      const acts = cell(tr, "", "acts");
      if (t.revoked_at) return;
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = T("js.tokens.revoke");
      b.dataset.tokenRevoke = t.id;
      b.dataset.name = t.name;
      acts.append(b);
    });
    list.append(table);
  }

  const fail = (e) => say(e.message, true);
  // auto-refresh replaces the box while a request is in flight: look it up again after every await
  const reload = (user) => {
    const box = document.querySelector('[data-tokens][data-user="' + user + '"]');
    return box ? load(box) : Promise.resolve();
  };
  document.addEventListener("click", async (e) => {
    const box = e.target.closest("[data-tokens]");
    if (!box) return;
    const user = box.dataset.user;
    if (e.target.closest("[data-token-new]")) {
      const made = await formDialog(document.getElementById("dlg-token-new"), {
        focus: "input[name=name]",
        submit: (f) => api("POST", "/api/v1/users/" + user + "/tokens", { name: f.elements.name.value.trim(), expires_at: f.elements.expires.value }),
      });
      if (!made) return;
      out.textContent = made.token;
      openDialog(once, "[data-token-copy]");
      reload(user).catch(fail);
      return;
    }
    const rv = e.target.closest("[data-token-revoke]");
    if (rv && await yes(T("js.tokens.confirm_revoke", rv.dataset.name), { danger: true })) {
      api("DELETE", "/api/v1/users/" + user + "/tokens/" + rv.dataset.tokenRevoke)
        .then(() => { say(T("js.tokens.revoked_ok")); return reload(user); }).catch(fail);
    }
  });

  // no clipboard without https: copy through a selection
  once.querySelector("[data-token-copy]").addEventListener("click", async () => {
    let ok = false;
    try { await navigator.clipboard.writeText(out.textContent); ok = true; } catch (e) {
      getSelection().selectAllChildren(out);
      ok = document.execCommand("copy");
    }
    say(ok ? T("js.tokens.copied") : T("js.tokens.copy_failed"), !ok);
  });

  window.TB.loadTokens = (box, user) => {
    box.dataset.user = user;
    box.querySelector("[data-tokens-list]").textContent = "";
    return load(box).catch(fail);
  };
  // the list moves into the new page
  const inPage = () => document.querySelector("#main [data-tokens-list]");
  window.TB.hooks.push({ save: inPage, restore(old) { const now = inPage(); if (old && now) now.replaceWith(old); } });
  document.querySelectorAll("[data-tokens][data-user]").forEach((box) => load(box).catch(fail));
})();
