// Общие отказы вызовов из скриптов: нет связи, вход истёк, ответ без JSON. Страница и набранное
// остаются, сообщение — на языке интерфейса.
(() => {
  "use strict";
  const T = window.t;
  let box = null, kind = "", leaving = false;
  window.addEventListener("pagehide", () => { leaving = true; });
  window.addEventListener("pageshow", () => { leaving = false; });

  function hide(only) {
    if (box && (!only || kind === only)) { box.remove(); box = null; kind = ""; }
  }

  // banner — постоянное сообщение: тост исчез бы раньше, чем человек вернётся из вкладки входа.
  function banner(k, text) {
    if (box && kind === k) return;
    hide();
    kind = k;
    box = document.createElement("div");
    box.id = "neterr";
    box.setAttribute("role", "alert");
    const span = document.createElement("span");
    span.textContent = text;
    box.append(span);
    if (k === "session") {
      const a = document.createElement("a");
      a.href = "/login?next=" + encodeURIComponent(location.pathname + location.search);
      a.target = "_blank";
      a.textContent = T("js.app.err_signin");
      box.append(a);
    }
    const x = document.createElement("button");
    x.type = "button";
    x.textContent = "×";
    x.setAttribute("aria-label", T("js.app.err_close"));
    x.addEventListener("click", () => hide());
    box.append(x);
    document.body.append(box);
  }

  function failure(message, status) {
    const e = new Error(message);
    e.status = status;
    return e;
  }

  async function request(url, opt) {
    try {
      const r = await fetch(url, opt);
      hide("offline");
      if (r.ok && !r.redirected && !String(url).startsWith("/healthz")) hide("session");
      return r;
    } catch (e) {
      if (opt && opt.signal && opt.signal.aborted || leaving) throw e; // отменили или истёк срок сами — это не потеря связи
      banner("offline", T("js.app.err_offline"));
      throw failure(T("js.app.err_offline"), 0);
    }
  }

  // text — что сказать об отказе: текст сервера на языке страницы, иначе по коду.
  function text(res, data) {
    if (data && data.error) return data.error;
    const key = "js.app.err_" + (res.status >= 500 ? 500 : res.status);
    const s = T(key);
    return s === key ? T("js.app.err_other", res.status) : s;
  }

  function signedOut() {
    banner("session", T("js.app.err_session"));
    return failure(T("js.app.err_session"), 401);
  }

  // Ни один отказ не проходит молча, даже без своего catch.
  window.addEventListener("unhandledrejection", (ev) => {
    const e = ev.reason;
    if (!e || e.cancelled || typeof e.status !== "number" || e.status === 0 || e.status === 401) return;
    const toast = document.getElementById("toast");
    if (window.TB && window.TB.say) window.TB.say(e.message, true);
    else if (toast) toast.textContent = e.message;
  });

  window.TBErr = { fetch: request, text, signedOut, banner, hide };
})();
