import conf from "../../../nginx.conf?raw";
import { expect, it } from "vitest";

// The real behaviour was checked against nginx 1.27 (POST -> 303 Location: /). This guards the
// config from regressing: a POST to /share-target before the service worker controls the page
// must not fall through to the GET-only static fallback (405).
it("redirects a POST to /share-target to the app shell with a relative 303", () => {
  const block =
    conf.match(/location = \/share-target \{([\s\S]*?)\n {4}\}/)?.[1] ?? "";
  expect(block).toContain("$request_method = POST");
  expect(block).toContain("return 303 /;");
  expect(block).toContain("absolute_redirect off;");
  expect(block).toContain("try_files /index.html");
});
