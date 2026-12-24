// Inlined in <head> so Firebase's static pages redirect before hydration.
(() => {
  let locale;
  try {
    locale = document.cookie.match(
      /(?:^|;\s*)PARAGLIDE_LOCALE=(en|ja)(?:;|$)/,
    )?.[1];
  } catch {
    // Cookies may be blocked. The URL still selects the language.
    return;
  }
  if (!locale || locale === document.documentElement.lang) {
    return;
  }

  const url = new URL(location.href);
  if (locale === "en") {
    url.pathname = url.pathname === "/" ? "/en" : `/en${url.pathname}`;
  } else {
    url.pathname = url.pathname.replace(/^\/en(?=\/|$)/, "") || "/";
  }
  if (url.href !== location.href) {
    location.replace(url.href);
  }
})();
