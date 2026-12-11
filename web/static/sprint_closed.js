// После смены спринта в списке страница перезагружается: фокус возвращается на список.
(() => {
  const sel = document.querySelector(".hist-nav select[name=sprint]");
  if (!sel) return;
  if (sessionStorage.getItem("hist-focus")) {
    sessionStorage.removeItem("hist-focus");
    sel.focus();
  }
  sel.addEventListener("change", () => sessionStorage.setItem("hist-focus", "1"));
})();
