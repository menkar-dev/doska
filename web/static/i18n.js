// Каталог сообщений для скриптов (DOSKA-37). Сервер кладёт ключи js.* текущего
// языка JSON-ом в data-i18n у <body>: inline-скриптов нет, CSP не ослаблена.
// t("ключ", аргументы...) подставляет %s по порядку; нет ключа — вернёт сам ключ.
(() => {
  let cat = {};
  try { cat = JSON.parse(document.body.dataset.i18n || "{}"); } catch (e) { cat = {}; }
  window.t = (key, ...args) => {
    let i = 0;
    const s = Object.prototype.hasOwnProperty.call(cat, key) ? cat[key] : key;
    return args.length ? s.replace(/%[sd]/g, () => (i < args.length ? String(args[i++]) : "")) : s;
  };
  document.documentElement.dataset.lang = document.documentElement.lang;
})();
