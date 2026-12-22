// Автообновление страниц в headless Chrome (BOARD-27, BOARD-40): чистая страница
// перечитывается сама, после действия диалог новой задачи не раскрывается,
// отправленный комментарий не возвращается в поле, несохранённый ввод не теряется
// и помечается «страница не обновляется».
//
// ПИШЕТ В БАЗУ (статус, комментарий) — только против одноразового экземпляра:
//   DB_PATH=./tmp.db LISTEN_ADDR=127.0.0.1:8190 TASKBOARD_TOKEN=<свой> DOSKA_ADMIN_PASSWORD=<пароль> ALLOWED_HOSTS=127.0.0.1:8190 go run ./cmd/doska &
//   TB_BASE=http://127.0.0.1:8190 TB_TOKEN=<свой> TB_PASSWORD=<пароль> node scripts/autorefresh.mjs
// TB_TOKEN — общий токен или личный (DB_PATH=./tmp.db go run ./cmd/doska -token-for autorefresh): с личным скрипт
// работает и при TASKBOARD_SHARED_TOKEN_MODE=off. В браузер входит owner с паролем TB_PASSWORD.
// Нужен Chrome (CHROME — путь, если не стандартный) и Node 22+. Около минуты.
import { spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const BASE = process.env.TB_BASE || "http://127.0.0.1:8190";
const TOKEN = process.env.TB_TOKEN;
const PORT = Number(process.env.CDP_PORT || 9361);
const PASSWORD = process.env.TB_PASSWORD;
if (!TOKEN || !PASSWORD) { console.error("TB_TOKEN или TB_PASSWORD не задан"); process.exit(2); }
// По общему токену запись подписывается author, личный называет автора сам.
const AUTHOR = TOKEN.startsWith("dsk_") ? {} : { author: "autorefresh" };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function rest(method, path, body) {
  const r = await fetch(BASE + path, { method, headers: { Authorization: "Bearer " + TOKEN, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body) });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(method + " " + path + ": " + r.status + " " + JSON.stringify(data));
  return data;
}

const chrome = spawn(process.env.CHROME || "C:/Program Files/Google/Chrome/Application/chrome.exe", [
  "--headless=new", "--remote-debugging-port=" + PORT, "--no-first-run", "--disable-gpu",
  "--user-data-dir=" + mkdtempSync(join(tmpdir(), "cdp-")), "about:blank"], { stdio: "ignore" });
process.on("exit", () => chrome.kill()); // и при сбое на полпути
let targets;
for (let i = 0; i < 40 && !targets; i++) {
  try { targets = await (await fetch(`http://127.0.0.1:${PORT}/json`)).json(); } catch { await sleep(250); }
}
const ws = new WebSocket(targets.find((t) => t.type === "page").webSocketDebuggerUrl);
await new Promise((r) => ws.addEventListener("open", r));
let seq = 0;
const wait = new Map(), errs = [];
ws.addEventListener("message", (m) => {
  const d = JSON.parse(m.data);
  if (d.id && wait.has(d.id)) { wait.get(d.id)(d); wait.delete(d.id); }
  if (d.method === "Runtime.exceptionThrown") errs.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
  if (d.method === "Page.javascriptDialogOpening") send("Page.handleJavaScriptDialog", { accept: true });
});
function send(method, params = {}) {
  const id = ++seq;
  ws.send(JSON.stringify({ id, method, params }));
  return new Promise((r) => wait.set(id, r));
}
async function ev(expr) {
  const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
  if (r.result.exceptionDetails) throw new Error(expr + ": " + r.result.exceptionDetails.exception?.description);
  return r.result.result.value;
}
async function go(url) { await send("Page.navigate", { url: BASE + url }); await sleep(1500); }
await send("Page.enable");
await send("Runtime.enable");
await send("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });

let failed = 0;
function check(name, ok, info) {
  console.log((ok ? "OK   " : "FAIL ") + name + (ok ? "" : "  " + JSON.stringify(info)));
  if (!ok) failed++;
}

await go("/login");
await ev(`document.querySelector("input[name=username]").value = "owner";
  document.querySelector("input[name=password]").value = ${JSON.stringify(PASSWORD)}; document.querySelector("form").submit()`);
await sleep(1500);
// Проект заводит владелец в браузере: личному токену агента это не по правам, а роль в новом проекте он получает сразу.
const made = await ev(`fetch("/api/v1/projects", { method: "POST", headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ key: "autorefresh", name: "Autorefresh" }) }).then((r) => r.status)`);
if (made !== 201 && made !== 409) throw new Error("проект не создан: " + made);
const task = await rest("POST", "/api/tasks", { title: "автообновление " + Date.now(), project: "autorefresh", ...AUTHOR });
for (const status of ["ready", "in_progress"]) await rest("PATCH", "/api/tasks/" + task.id, { status, ...AUTHOR }); // на доску

// 1. Чистая доска перечитывается сама: метка в #main пропадает, изменение по API видно.
await go("/");
await ev(`document.activeElement.blur(); document.getElementById("main").append(Object.assign(document.createElement("i"), { id: "probe" }))`);
await rest("PATCH", "/api/tasks/" + task.id, { title: "переименована по API", ...AUTHOR });
await sleep(17000);
check("доска обновилась сама за 17 с", await ev(`!document.getElementById("probe") && document.body.innerText.includes("переименована по API")`));
check("пометки «не обновляется» нет", await ev(`!document.getElementById("stale") || document.getElementById("stale").hidden`));

// 2. После действия диалог новой задачи не раскрывается.
await ev(`(() => { const s = document.querySelector('select[data-status-of="${task.id}"]');
  s.value = s.options[1].value; s.dispatchEvent(new Event("change", { bubbles: true })); })()`);
await sleep(1500);
check("после смены статуса диалоги закрыты", await ev(`!document.querySelector("dialog[open]")`));

// 3. Отправленный комментарий не возвращается в поле.
await go("/t/" + task.id);
await ev(`(() => { const f = document.querySelector("form[data-form=comment]"); f.querySelector("textarea").value = "проверка автообновления";
  f.requestSubmit(); })()`);
await sleep(1500);
const t = await rest("GET", "/api/tasks/" + task.id);
check("комментарий записан", (t.log || t.entries || []).some((e) => e.text === "проверка автообновления") || JSON.stringify(t).includes("проверка автообновления"));
check("поле комментария пустое", await ev(`document.querySelector("form[data-form=comment] textarea").value === ""`));

// 4. Несохранённый ввод: страница не перечитывается, ввод цел, пометка видна.
await ev(`(() => { const ta = document.querySelector("form[data-form=comment] textarea"); ta.value = "черновик"; ta.blur();
  document.getElementById("main").append(Object.assign(document.createElement("i"), { id: "probe" })); })()`);
await sleep(32000);
check("с черновиком страница не перечитана", await ev(`!!document.getElementById("probe")`));
check("черновик на месте", await ev(`document.querySelector("form[data-form=comment] textarea").value === "черновик"`));
check("пометка «не обновляется» видна", await ev(`!!document.getElementById("stale") && !document.getElementById("stale").hidden`));
check("ошибок JS нет", errs.length === 0, errs);

ws.close();
chrome.kill();
console.log(failed ? `провалено: ${failed}` : "всё прошло");
process.exit(failed ? 1 : 0);
