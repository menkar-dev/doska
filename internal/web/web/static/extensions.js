// The settings of extensions: the board's list and page, and the switches of a project.
(() => {
  const { api, say, yes } = window.TB;
  const T = window.t;
  const MAX = 1 << 20;
  const later = (msg) => { say(msg); setTimeout(() => location.reload(), 600); };
  const fail = (e) => say(e.message, true);
  const path = (...p) => "/api/v1/extensions" + p.map((x) => "/" + encodeURIComponent(x)).join("");
  const mk = (tag, cls, text) => { const x = document.createElement(tag); if (cls) x.className = cls; if (text != null) x.textContent = text; return x; };

  const base64 = (file) => new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result).split(",")[1] || "");
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });

  // where the rule stops until required settings are filled in; "" when nowhere
  const stops = (r) => {
    const names = (r.needs_settings || []).map((u) => u.name);
    if (r.needs_settings_hidden) names.push(T("js.extensions.stops_more", r.needs_settings_hidden));
    return names.length ? T("js.extensions.stops", names.join(", ")) : "";
  };

  // what the chosen file would do, before anything is installed
  function confirmInstall(p) {
    return new Promise((resolve) => {
      const d = mk("dialog", "modal"), form = mk("form", "modal-form"), can = mk("ul", "ext-can f-wide");
      d.id = "ext-dialog";
      form.method = "dialog";
      form.append(mk("h2", "", T(p.installed ? "js.extensions.update_q" : "js.extensions.install_q", p.name)));
      form.append(mk("p", "f-wide ext-meta", T("js.extensions.version", p.version) + (p.author ? " · " + p.author : "") + (p.installed ? " · " + T("js.extensions.was", p.installed) : "")));
      if (p.description) form.append(mk("p", "f-wide", p.description));
      can.append(mk("li", "", T("js.extensions.can_see")), mk("li", "", T("js.extensions.can_refuse")));
      const acts = mk("div", "modal-acts");
      const no = mk("button", "", T("js.app.ack_cancel")), go = mk("button", "primary", T(p.installed ? "js.extensions.update" : "js.extensions.install"));
      no.type = "button";
      go.value = "ok";
      acts.append(no, go);
      form.append(can, mk("p", "f-wide ext-meta", T("js.extensions.cannot")), mk("p", "f-wide", T(p.installed ? "js.extensions.after_update" : "js.extensions.after")));
      if (stops(p)) form.append(mk("p", "f-wide bad", stops(p)));
      form.append(acts);
      d.append(form);
      no.addEventListener("click", () => d.close(""));
      d.addEventListener("close", () => { resolve(d.returnValue === "ok"); d.remove(); });
      document.body.append(d);
      d.showModal();
    });
  }

  async function install(file) {
    if (file.size > MAX) return say(T("js.extensions.too_big"), true);
    const pack = await base64(file);
    const p = await api("POST", path(), { package: pack, preview: true });
    if (!(await confirmInstall(p))) return;
    await api("POST", path(), { package: pack });
    later(T("js.extensions.installed"));
  }

  if (document.getElementById("dlg-rule")) {
    window.TB.creators.rule = async () => {
      const d = await window.TB.keyedDialog("dlg-rule", {
        submit: async (v) => {
          const taken = await api("GET", path(v.id)).then(() => true, (e) => { if (e.status === 404) return false; throw e; });
          if (taken) throw new Error(T("js.extensions.id_taken"));
          return v;
        },
      });
      if (d) location.href = "/settings/new-rule?" + new URLSearchParams(d);
    };
  }

  const admin = document.querySelector("[data-ext-admin]");
  if (admin) {
    admin.addEventListener("change", (e) => {
      const input = e.target;
      if (!input.matches("[data-ext-file]")) return;
      const f = input.files[0];
      input.value = "";
      if (f) install(f).catch(fail);
    }, true);
    admin.addEventListener("click", async (e) => {
      const b = e.target.closest("button");
      if (!b) return;
      const holder = b.closest("[data-ext]"), id = holder && holder.dataset.ext;
      try {
        if (b.hasAttribute("data-ext-install")) admin.querySelector("[data-ext-file]").click();
        else if (b.hasAttribute("data-ext-on") || b.hasAttribute("data-ext-off")) {
          await api("PUT", path(id), { enabled: b.hasAttribute("data-ext-on") });
          later(T("js.extensions.saved"));
        } else if (b.dataset.extVersion) {
          const warn = stops(await api("PUT", path(id), { version: b.dataset.extVersion }));
          if (!warn) return later(T("js.extensions.saved"));
          say(warn, true);
          setTimeout(() => location.reload(), 5000);
        } else if (b.hasAttribute("data-ext-project-off")) {
          const project = b.closest("[data-project]").dataset.project;
          await api("PUT", "/api/v1/projects/" + encodeURIComponent(project) + "/extensions/" + encodeURIComponent(id), { on: false, strict: false });
          later(T("js.extensions.saved"));
        } else if (b.hasAttribute("data-ext-remove")) {
          if (!(await yes(T("js.extensions.remove_q", admin.dataset.name), { danger: true }))) return;
          await api("DELETE", path(id));
          say(T("js.extensions.removed"));
          setTimeout(() => { location.href = "/settings/workspace#extensions"; }, 600);
        }
      } catch (err) { fail(err); }
    });
  }

  const project = document.querySelector("[data-ext-project]");
  if (project) {
    project.addEventListener("change", (e) => {
      if (!e.target.matches("[data-ext-use]")) return;
      for (const x of e.target.closest("[data-ext]").querySelectorAll(".ext-strict, .ext-set")) x.hidden = !e.target.checked;
    });
    project.addEventListener("click", async (e) => {
      if (!e.target.closest("[data-save]")) return;
      const url = "/api/v1/projects/" + encodeURIComponent(project.dataset.extProject) + "/extensions/";
      try {
        for (const row of project.querySelectorAll("[data-ext]")) {
          const use = row.querySelector("[data-ext-use]"), strict = row.querySelector("[data-ext-strict]");
          const settings = {};
          let changed = [use, strict].some((i) => i && String(i.checked) !== i.dataset.orig);
          for (const i of row.querySelectorAll("[data-ext-set]")) {
            const box = i.dataset.type === "boolean";
            // a number field with a slip in it reads as empty
            if (i.validity.badInput) throw new Error(T("js.extensions.bad_number", row.querySelector(`label[for="${i.id}"]`).firstChild.textContent));
            if ((box ? String(i.checked) : i.value) === i.dataset.orig) continue;
            settings[i.dataset.extSet] = box ? i.checked : i.value === "" ? null : i.dataset.type === "number" ? Number(i.value) : i.value;
            changed = true;
          }
          if (changed && !use.disabled) await api("PUT", url + encodeURIComponent(row.dataset.ext), { on: use.checked, strict: !!strict && strict.checked, settings });
        }
        later(T("js.extensions.saved"));
      } catch (err) { fail(err); }
    });
  }
})();
