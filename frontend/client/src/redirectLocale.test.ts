import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

import { describe, expect, test } from "bun:test";

const script = readFileSync(
  new URL("./redirectLocale.js", import.meta.url),
  "utf8",
);

function redirect(path: string, lang: string, cookie: string) {
  let destination: string | undefined;
  runInNewContext(script, {
    URL,
    document: { cookie, documentElement: { lang } },
    location: {
      href: `https://example.com${path}`,
      replace(href: string) {
        destination = href;
      },
    },
  });
  return destination;
}

describe("saved language redirects", () => {
  test("uses the URL without a valid preference", () => {
    expect(redirect("/en", "en", "")).toBeUndefined();
    expect(redirect("/", "ja", "PARAGLIDE_LOCALE=english")).toBeUndefined();
  });

  test("redirects both homepages without looping", () => {
    const english = "PARAGLIDE_LOCALE=en";
    const japanese = "PARAGLIDE_LOCALE=ja";
    expect(redirect("/", "ja", english)).toBe("https://example.com/en");
    expect(redirect("/en", "en", english)).toBeUndefined();
    expect(redirect("/en", "en", japanese)).toBe("https://example.com/");
    expect(redirect("/", "ja", japanese)).toBeUndefined();
  });

  test("preserves the requested deep link, query and fragment", () => {
    const path = "/plans/123/edit?ref=a%26b#ingredients";
    expect(redirect(path, "ja", "other=1; PARAGLIDE_LOCALE=en")).toBe(
      `https://example.com/en${path}`,
    );
    expect(redirect(`/en${path}`, "en", "PARAGLIDE_LOCALE=ja; other=1")).toBe(
      `https://example.com${path}`,
    );
  });
});
