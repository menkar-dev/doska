// js.* keys arrive as JSON in data-i18n of <body>, so no inline scripts and CSP stays strict. t() fills %s in order
// and returns the key when it is missing. tn() picks key.one/few/many/other and passes n first.
(() => {
  let cat = {};
  try { cat = JSON.parse(document.body.dataset.i18n || "{}"); } catch (e) { cat = {}; }
  const has = (key) => Object.prototype.hasOwnProperty.call(cat, key);
  window.t = (key, ...args) => {
    let i = 0;
    const s = has(key) ? cat[key] : key;
    // "%%" is a literal "%": the server doubles it in a status name
    return s.replace(/%([sd%])/g, (m, c) => (c === "%" ? "%" : args.length ? (i < args.length ? String(args[i++]) : "") : m));
  };
  const own = new Intl.PluralRules(document.documentElement.lang || "en"), base = new Intl.PluralRules("en");
  window.tn = (key, n, ...args) => {
    const c = Number(n) || 0, k = key + "." + own.select(c);
    return window.t(has(k) ? k : key + "." + base.select(c), c, ...args); // no such form: use the English one
  };
})();
