// A trial of the rule in the editor on a real issue. Without the editor, as on a phone, the saved files are asked.
(() => {
  const box = document.querySelector("[data-trial]");
  if (!box) return;
  const { api, say } = window.TB;
  const T = (k, ...a) => window.t("js.luatrial." + k, ...a);
  const form = box.querySelector("form"), out = box.querySelector("[data-trial-out]"), f = form.elements, go = form.querySelector("button");
  const mk = (tag, cls, text) => { const x = document.createElement(tag); if (cls) x.className = cls; if (text != null) x.textContent = text; return x; };
  const NEW = "+new";
  const files = () => (window.LuaEditor ? window.LuaEditor.files() : [...document.querySelectorAll("[data-lua-plain] pre[data-name]")].map((p) => ({ name: p.dataset.name, text: p.textContent })));
  box.hidden = false;
  for (const b of document.querySelectorAll("[data-trial-again]")) b.hidden = false;

  // the statuses are those of the issue's own workflow
  let known = "", asked = 0;
  async function readIssue() {
    const ref = f.issue.value.trim(), mine = ++asked;
    if (ref === known) return;
    known = "";
    for (const x of [f.from, f.to, go]) x.disabled = true;
    f.from.replaceChildren();
    f.to.replaceChildren();
    out.replaceChildren();
    if (!ref) return;
    try {
      const it = await api("GET", "/api/v1/issues/" + encodeURIComponent(ref));
      const w = await api("GET", "/api/v1/projects/" + encodeURIComponent(it.project || "-") + "/workflow");
      if (mine !== asked) return;
      const at = w.statuses.findIndex((s) => s.key === it.status);
      const option = (s) => new Option(s.key === it.status ? T("now", s.label) : s.label, s.key);
      f.from.append(...w.statuses.map(option), new Option(T("new"), NEW));
      f.to.append(...w.statuses.map((s) => new Option(s.label, s.key)));
      f.from.value = it.status;
      f.to.selectedIndex = at + 1 < w.statuses.length ? at + 1 : Math.max(at - 1, 0);
      for (const x of [f.from, f.to, go]) x.disabled = false;
      known = ref;
    } catch (e) {
      if (mine === asked) out.replaceChildren(mk("p", "bad", e.message));
    }
  }

  function draw(r) {
    if (r.problem) {
      const at = r.problem.file ? r.problem.file + (r.problem.line ? ":" + r.problem.line : "") + " " : "";
      return out.replaceChildren(mk("p", "bad", at + r.problem.text));
    }
    const cls = { pass: "st-passed", warn: "st-when" }[r.answer] || "st-failed";
    const p = mk("p"), rows = [p];
    p.append(mk("span", "run-st cd-st " + cls, T(r.answer)), " ", r.text || "", " ", mk("span", "ext-meta", T("took", String(r.ms))));
    if (r.printed) rows.push(mk("b", "", T("printed")), mk("pre", "", r.printed));
    const read = mk("details"), pre = mk("pre", "", JSON.stringify(r.read, null, 2));
    pre.tabIndex = 0;
    read.append(mk("summary", "", T("read")), pre);
    rows.push(read);
    if (r.test && window.LuaEditor) {
      const b = mk("button", "", T("save"));
      b.type = "button";
      b.dataset.trialSave = "";
      b.addEventListener("click", () => { say(T("saved", window.LuaEditor.add("tests/", "trial", r.test))); b.disabled = true; });
      if (r.test_differs) rows.push(mk("p", "ext-meta", T("differs")));
      rows.push(b);
    }
    out.replaceChildren(...rows);
  }

  async function ask() {
    go.disabled = true;
    out.replaceChildren(mk("p", "muted", T("running")));
    const fresh = f.from.value === NEW;
    try {
      draw(await api("POST", "/api/v1/extensions/trial", { files: files(), issue: known, from: fresh ? "" : f.from.value, new: fresh, to: f.to.value, who: f.who.value.trim() }));
    } catch (e) { out.replaceChildren(mk("p", "bad", e.message)); }
    go.disabled = !known;
  }

  f.issue.addEventListener("change", readIssue);
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    await readIssue();
    if (known) ask();
  });
  document.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-trial-again]");
    if (!b) return;
    f.issue.value = b.dataset.issue;
    f.who.value = b.dataset.who;
    box.scrollIntoView({ block: "nearest" });
    known = "";
    await readIssue();
    if (!known) return;
    f.from.value = b.dataset.from || NEW;
    f.to.value = b.dataset.to;
    // a status may have gone from the workflow since
    if (f.from.selectedIndex >= 0 && f.to.selectedIndex >= 0) ask();
  });
})();
