// Экран планирования спринта (DOSKA-43, /sprints/plan). Свой код поверх app.js:
// тот же api(), тот же refresh() и тот же тост; своего состояния страница не
// держит — каждое действие идёт через POST /api/sprints/{id}/plan, затем
// #main перечитывается с сервера.
(function () {
  "use strict";
  const TB = window.TB;
  const main = document.getElementById("main");
  if (!TB || !main.querySelector("[data-plan]")) return;

  // «+ New sprint» — пустой спринт с именем по умолчанию («Sprint N»), и сразу на него.
  main.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-plan-new]");
    if (!b) return;
    b.disabled = true;
    try {
      const sp = await TB.api("POST", "/api/sprints", { author: TB.owner });
      location.href = "/sprints/plan?sprint=" + sp.id;
    } catch (err) {
      TB.say(err.message, true);
      b.disabled = false;
    }
  });
})();
