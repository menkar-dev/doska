// Каталог сообщений для скриптов. Сервер кладёт ключи js.* текущего языка JSON-ом в
// data-i18n у <body>: inline-скриптов нет, CSP не ослаблена. t("ключ",
// аргументы...) подставляет %s по порядку; нет ключа — вернёт сам ключ.
// tn("ключ", n, аргументы...) — форма числа ключ.one/few/many/other по языку страницы, n подставляется первым.
(() => {
  let cat = {};
  try { cat = JSON.parse(document.body.dataset.i18n || "{}"); } catch (e) { cat = {}; }
  const has = (key) => Object.prototype.hasOwnProperty.call(cat, key);
  window.t = (key, ...args) => {
    let i = 0;
    const s = has(key) ? cat[key] : key;
    // «%%» — буквальный «%» (в имени статуса из процесса его удваивает сервер).
    return s.replace(/%([sd%])/g, (m, c) => (c === "%" ? "%" : args.length ? (i < args.length ? String(args[i++]) : "") : m));
  };
  const own = new Intl.PluralRules(document.documentElement.lang || "en"), base = new Intl.PluralRules("en");
  window.tn = (key, n, ...args) => {
    const c = Number(n) || 0, k = key + "." + own.select(c);
    return window.t(has(k) ? k : key + "." + base.select(c), c, ...args); // формы нет — английская
  };
})();
