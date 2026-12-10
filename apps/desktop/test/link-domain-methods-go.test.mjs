import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";

import { PRESENTATION_ROUTES, TYPED_METHODS, TYPED_ROUTES } from "../src/main/link-domain-routes.mjs";

// The Gateway's domain.call method table: registerLinkDomain calls in the
// gateway package (services/gateway/internal/gateway/link_domain*.go).
const GATEWAY = new URL("../../../services/gateway/internal/gateway/", import.meta.url);

// Domains the Gateway serves to other clients that the desktop does not
// call. Their methods are exempt; a desktop method in one of them, or a
// domain that is gone, fails so the list stays current.
const OTHER_CLIENT_DOMAINS = Object.freeze({
  goals: "the phone and watch goal screens",
  xfeed: "the phone's X feed",
});

// The end of the Go string, rune or comment starting at i.
function skipGoToken(source, i) {
  const fail = () => { throw new Error(`unterminated Go token at ${i}`); };
  if (source.startsWith("//", i)) { const end = source.indexOf("\n", i); return end < 0 ? source.length : end; }
  if (source.startsWith("/*", i)) { const end = source.indexOf("*/", i + 2); return end < 0 ? fail() : end + 2; }
  if (source[i] === "`") { const end = source.indexOf("`", i + 1); return end < 0 ? fail() : end + 1; }
  const quote = source[i];
  for (let j = i + 1; j < source.length; j++) {
    if (source[j] === "\\") { j++; continue; }
    if (source[j] === quote) return j + 1;
    if (source[j] === "\n") break;
  }
  return fail();
}

// The source with its comments blanked; strings and runes stay.
function withoutGoComments(source) {
  let out = "", i = 0;
  while (i < source.length) {
    const c = source[i];
    if (c === '"' || c === "'" || c === "`" || source.startsWith("//", i) || source.startsWith("/*", i)) {
      const end = skipGoToken(source, i);
      out += c === "/" ? source.slice(i, end).replaceAll(/[^\n]/gu, " ") : source.slice(i, end);
      i = end;
      continue;
    }
    out += c;
    i++;
  }
  return out;
}

// The method keys at the top level of each registerLinkDomain map literal.
function goDomainMethods(raw) {
  const source = withoutGoComments(raw);
  const methods = [];
  for (const call of source.matchAll(/registerLinkDomain\(\s*"([^"]+)"\s*,\s*map\[string\]linkDomainMethod\{/gu)) {
    let depth = 1, i = call.index + call[0].length;
    while (depth > 0) {
      if (i >= source.length) throw new Error(`unterminated registerLinkDomain("${call[1]}")`);
      const c = source[i];
      if (c === '"' || c === "'" || c === "`" || source.startsWith("//", i) || source.startsWith("/*", i)) {
        const end = skipGoToken(source, i);
        if (c === '"' && depth === 1 && /^\s*:/u.test(source.slice(end))) methods.push({ domain: call[1], name: JSON.parse(source.slice(i, end)) });
        i = end;
        continue;
      }
      if ("{([".includes(c)) depth++;
      else if ("})]".includes(c)) depth--;
      i++;
    }
  }
  return methods;
}

function gatewayMethods() {
  const files = fs.readdirSync(GATEWAY).filter((name) => name.endsWith(".go") && !name.endsWith("_test.go"));
  return files.flatMap((name) => goDomainMethods(fs.readFileSync(new URL(name, GATEWAY), "utf8")).map((method) => ({ ...method, file: name })));
}

// Every domain method the desktop calls: the typed routes' and the named
// methods, and the presentation reads.
function desktopMethods() {
  for (const route of TYPED_ROUTES) {
    if (typeof route.op === "string") assert.ok(TYPED_METHODS.has(route.op), route.op);
  }
  return new Set([...TYPED_METHODS.keys(), ...Object.values(PRESENTATION_ROUTES)]);
}

test("the Go method table parser reads registerLinkDomain maps", () => {
  const source = `package gateway
func init() {
	// registerLinkDomain("ignored", map[string]linkDomainMethod{"no.thing": {}})
	registerLinkDomain("demo", map[string]linkDomainMethod{
		"demo.list": {Call: func(ctx context.Context) (any, error) { return map[string]string{"nested": "}"}, nil }},
		"demo.save":   linkReply(true, func(_ context.Context, a struct{ X string \`json:"x"\` }) domainReply { r := '{'; _ = r; return reply(200, "demo.not_a_key") }),
		/* "demo.commented": {}, */
		"demo.sub.get": complete,
	})
}`;
  assert.deepEqual(goDomainMethods(source).map((method) => method.name), ["demo.list", "demo.save", "demo.sub.get"]);
});

test("the desktop's domain methods and the Gateway's domain.call methods are the same", () => {
  const gateway = gatewayMethods();
  const desktop = desktopMethods();
  // The desktop sends a method's first segment as its domain.
  for (const { domain, name, file } of gateway) assert.equal(name.split(".")[0], domain, `${file}: ${name}`);
  const names = new Set(gateway.map((method) => method.name));
  assert.equal(names.size, gateway.length, "a Gateway method is registered twice");
  const domains = new Set(gateway.map((method) => method.domain));
  for (const domain of Object.keys(OTHER_CLIENT_DOMAINS)) assert.ok(domains.has(domain), `exempt domain ${domain} is no longer served`);

  const desktopOnly = [...desktop].filter((name) => !names.has(name)).sort();
  const gatewayOnly = [...names].filter((name) => !desktop.has(name) && !Object.hasOwn(OTHER_CLIENT_DOMAINS, name.split(".")[0])).sort();
  const exemptUsed = [...desktop].filter((name) => Object.hasOwn(OTHER_CLIENT_DOMAINS, name.split(".")[0])).sort();
  assert.deepEqual({ desktopOnly, gatewayOnly, exemptUsed }, { desktopOnly: [], gatewayOnly: [], exemptUsed: [] });
});
