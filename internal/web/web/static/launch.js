// Запуск агента: кнопки и живое состояние на странице задачи, программы запуска в настройках проекта.
(function () {
  "use strict";
  const T = window.t;
  const { api, yes, say, formDialog, openDialog, refresh } = window.TB;
  const fail = (e) => say(e.message, true);
  const main = document.getElementById("main");

  async function reload(selector) {
    const r = await TBErr.fetch(location.href, { cache: "no-store" });
    if (!r.ok) throw new Error(TBErr.text(r));
    const fresh = new DOMParser().parseFromString(await r.text(), "text/html").querySelector(selector);
    const now = main.querySelector(selector);
    if (fresh && now) now.replaceWith(fresh);
  }

  // ---------- страница задачи ----------
  const panel = () => main.querySelector("[data-runs]");
  const issuePath = (p) => "/api/v1/issues/" + p.dataset.runs;

  function pick(p) {
    return formDialog(document.getElementById("dlg-launch"), {
      focus: "select[name=who]",
      submit: (f) => {
        const v = f.elements.who.value, i = v.indexOf(":");
        return api("POST", issuePath(p) + "/launch", { [v.slice(0, i)]: v.slice(i + 1) });
      },
    });
  }

  main.addEventListener("click", async (e) => {
    const p = e.target.closest("[data-runs]"), b = e.target.closest("button");
    if (!p || !b) return;
    try {
      if (p.dataset.lost && b.matches("[data-launch], [data-run-retry]") &&
          !await yes(T("js.app.launch_lost", p.dataset.lost), { danger: true })) return;
      if (b.matches("[data-launch]")) {
        const done = b.dataset.launch ? await api("POST", issuePath(p) + "/launch", { agent: b.dataset.launch }) : await pick(p);
        if (!done) return;
        say(T("js.launch.queued"));
      } else if (b.matches("[data-run-stop]")) {
        if (!await yes(T("js.launch.confirm_stop", b.dataset.who), { danger: true })) return;
        await api("POST", issuePath(p) + "/runs/" + b.dataset.runStop + "/stop", {});
      } else if (b.matches("[data-run-retry]")) {
        await api("POST", issuePath(p) + "/runs/" + b.dataset.runRetry + "/retry", {});
        say(T("js.launch.queued"));
      } else return;
    } catch (x) { fail(x); }
    refresh();
  });

  // Идущий запуск меняется чаще, чем обновляется страница: спрашивается только он.
  let asking = false;
  setInterval(async () => {
    const p = panel();
    if (!p || !p.hasAttribute("data-active") || document.hidden || asking) return;
    asking = true;
    try {
      const v = await api("GET", issuePath(p) + "/runs"), r = v.runs[0];
      const seen = r ? [r.id, r.state, r.note_code || "", r.note || "", v.connected].join("|") : "";
      if (panel() === p && seen !== p.dataset.seen) await reload("[data-runs]");
    } catch (x) { /* следующая попытка — через три секунды */ }
    asking = false;
  }, 3000);

  // ---------- настройки проекта ----------
  const box = () => main.querySelector("[data-runners]");
  if (!box()) return;
  const project = "/api/v1/projects/" + encodeURIComponent(box().dataset.runners);
  const once = document.getElementById("dlg-runner-once"), out = once.querySelector("[data-token-once]");
  const wipe = () => { out.textContent = ""; };
  once.addEventListener("submit", wipe);
  once.addEventListener("close", wipe);
  window.addEventListener("pagehide", wipe);

  main.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-launch-person]");
    if (!b) return;
    try {
      await api("PUT", "/api/v1/launch/people/" + b.dataset.launchPerson, { on: "allow" in b.dataset });
      await reload("[data-launch-people]");
    } catch (x) { fail(x); }
  });

  main.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-runners] button");
    if (!b) return;
    const d = b.dataset;
    try {
      if ("runnerNew" in d) {
        const made = await formDialog(document.getElementById("dlg-runner-new"), {
          focus: "input[name=name]",
          submit: (f) => api("POST", project + "/runners", { name: f.elements.name.value.trim() }),
        });
        if (!made) return;
        out.textContent = made.token;
        openDialog(once, "[data-runner-copy]");
      } else if (d.runnerAdd) {
        await api("PUT", project + "/runners/" + d.runnerAdd, { on: true });
      } else if (d.runnerRemove) {
        await api("PUT", project + "/runners/" + d.runnerRemove, { on: false });
      } else if (d.runnerRevoke) {
        if (!await yes(T("js.launch.confirm_revoke", d.name), { danger: true })) return;
        await api("DELETE", "/api/v1/runners/" + d.runnerRevoke);
        say(T("js.launch.revoked"));
      } else return;
    } catch (x) { fail(x); }
    reload("[data-runners]").catch(fail);
  });

  once.querySelector("[data-runner-copy]").addEventListener("click", async () => {
    let ok = false;
    try { await navigator.clipboard.writeText(out.textContent); ok = true; } catch (e) {
      getSelection().selectAllChildren(out);
      ok = document.execCommand("copy");
    }
    say(ok ? T("js.launch.copied") : T("js.launch.copy_failed"), !ok);
  });
  // Страница настроек тяжёлая: спрашивается только список программ, а страница — когда он изменился.
  setInterval(async () => {
    if (document.hidden || document.querySelector("dialog[open]") || asking) return;
    asking = true;
    try {
      const v = await api("GET", project + "/launch"), b = box();
      const seen = v.runners.map((r) => r.id + "|" + r.connected + "|" + (r.projects || []).join(",") + ";").join("");
      if (b && seen !== b.dataset.seen) await reload("[data-runners]");
    } catch (x) { /* следующая попытка — через пять секунд */ }
    asking = false;
  }, 5000);
})();
