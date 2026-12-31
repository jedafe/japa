import { describe, expect, test } from "bun:test";
import {
  isSelectorParseError,
  isSelectorWaitTimeout,
  isTargetNavigationError,
  DEFAULT_VIEWPORT_HEIGHT,
  DEFAULT_VIEWPORT_WIDTH,
  MAX_FULL_PAGE_HEIGHT,
  MAX_VIEWPORT_HEIGHT,
  MAX_VIEWPORT_WIDTH,
  MIN_VIEWPORT_WIDTH,
  imageDimensions,
  normalizeScreenshotParams,
} from "./screenshot.ts";

describe("normalizeScreenshotParams", () => {
  test("defaults apply when nothing is provided", () => {
    const { params, error } = normalizeScreenshotParams({});
    expect(error).toBeUndefined();
    expect(params).toEqual({
      viewportWidth: DEFAULT_VIEWPORT_WIDTH,
      viewportHeight: DEFAULT_VIEWPORT_HEIGHT,
      fullPage: false,
      format: "png",
      quality: 80,
    });
  });

  test("format accepts jpeg and png", () => {
    expect(normalizeScreenshotParams({ format: "jpeg" }).params?.format).toBe("jpeg");
    expect(normalizeScreenshotParams({ format: "png" }).params?.format).toBe("png");
  });

  test("unknown format is a 400-class error, never a silent substitution", () => {
    const { params, error } = normalizeScreenshotParams({ format: "webp" });
    expect(params).toBeUndefined();
    expect(error).toMatch(/png or jpeg/);
  });

  test("viewport dimensions clamp into supported bounds", () => {
    const wide = normalizeScreenshotParams({ viewport_width: 9999, viewport_height: 1 }).params;
    expect(wide?.viewportWidth).toBe(MAX_VIEWPORT_WIDTH);
    expect(wide?.viewportHeight).toBe(200);

    const narrow = normalizeScreenshotParams({ viewport_width: 10, viewport_height: 99999 }).params;
    expect(narrow?.viewportWidth).toBe(MIN_VIEWPORT_WIDTH);
    expect(narrow?.viewportHeight).toBe(MAX_VIEWPORT_HEIGHT);
  });

  test("full_page requires an explicit boolean true", () => {
    expect(normalizeScreenshotParams({ full_page: true }).params?.fullPage).toBe(true);
    expect(normalizeScreenshotParams({ full_page: "true" }).params?.fullPage).toBe(false);
    expect(normalizeScreenshotParams({}).params?.fullPage).toBe(false);
  });

  test("quality clamps to 1..100", () => {
    expect(normalizeScreenshotParams({ quality: 0 }).params?.quality).toBe(1);
    expect(normalizeScreenshotParams({ quality: 500 }).params?.quality).toBe(100);
    expect(normalizeScreenshotParams({ quality: 65 }).params?.quality).toBe(65);
  });

  test("string-encoded numerics are coerced", () => {
    const { params } = normalizeScreenshotParams({ viewport_width: "1280" });
    expect(params?.viewportWidth).toBe(1280);
  });
});

describe("imageDimensions", () => {
  // Minimal valid PNG: signature + IHDR length/type + width/height.
  function pngWith(width: number, height: number): Buffer {
    const buf = Buffer.alloc(33);
    buf.writeUInt32BE(0x89504e47, 0); // PNG signature high bytes
    buf.writeUInt32BE(13, 8); // IHDR chunk length
    buf.writeUInt32BE(0x49484452, 12); // "IHDR"
    buf.writeUInt32BE(width, 16);
    buf.writeUInt32BE(height, 20);
    return buf;
  }

  test("reads PNG dimensions from the IHDR header", () => {
    const dims = imageDimensions(pngWith(1440, 900), "png");
    expect(dims).toEqual({ width: 1440, height: 900 });
  });

  test("returns null for truncated PNG", () => {
    expect(imageDimensions(Buffer.alloc(10), "png")).toBeNull();
  });

  test("reads JPEG dimensions from the SOF0 marker", () => {
    // SOI + APP0 (len 16) + SOF0 with height/width.
    const buf = Buffer.alloc(64);
    buf[0] = 0xff;
    buf[1] = 0xd8; // SOI
    buf[2] = 0xff;
    buf[3] = 0xe0; // APP0
    buf.writeUInt16BE(16, 4); // APP0 length → next marker at 2+2+16=20
    buf[20] = 0xff;
    buf[21] = 0xc0; // SOF0
    buf.writeUInt16BE(17, 22); // SOF0 segment length
    buf[24] = 8; // precision
    buf.writeUInt16BE(600, 25); // height at offset+5
    buf.writeUInt16BE(800, 27); // width at offset+7
    const dims = imageDimensions(buf, "jpeg");
    expect(dims).toEqual({ width: 800, height: 600 });
  });

  test("returns null for non-jpeg bytes", () => {
    expect(imageDimensions(Buffer.from("not a jpeg"), "jpeg")).toBeNull();
  });
});

describe("full-page height cap", () => {
  test("cap constant is the spec'd 8000px", () => {
    expect(MAX_FULL_PAGE_HEIGHT).toBe(8000);
  });
});

import { authWallRedirect } from "./screenshot.ts";

describe("authWallRedirect", () => {
  test("flags a linkedin authwall redirect", () => {
    expect(
      authWallRedirect(
        "https://www.linkedin.com/in/example",
        "https://www.linkedin.com/authwall?trk=gf&sessionRedirect=https%3A%2F%2Fwww.linkedin.com%2Fin%2Fexample",
      ),
    ).toBe(true);
  });

  test("flags a generic login redirect", () => {
    expect(authWallRedirect("https://example.org/article/42", "https://example.org/login?next=/article/42")).toBe(true);
  });

  test("flags signin path variants", () => {
    expect(authWallRedirect("https://example.org/docs", "https://example.org/signin")).toBe(true);
    expect(authWallRedirect("https://example.org/docs", "https://example.org/sign-in")).toBe(true);
  });

  test("does not flag an explicitly targeted login page", () => {
    expect(authWallRedirect("https://example.org/login", "https://example.org/login")).toBe(false);
  });

  test("does not flag ordinary redirects", () => {
    expect(authWallRedirect("https://example.org/old-page", "https://example.org/new-page")).toBe(false);
    expect(authWallRedirect("http://example.com", "https://example.com/")).toBe(false);
  });

  test("does not flag non-auth content that merely contains auth words", () => {
    expect(authWallRedirect("https://example.org/a", "https://example.org/help/how-to-login")).toBe(false);
  });

  test("handles unparseable input safely", () => {
    expect(authWallRedirect("not a url", "also not")).toBe(false);
  });
});

describe("isTargetNavigationError", () => {
  test("classifies target-side navigation failures", () => {
    expect(isTargetNavigationError("page.goto: net::ERR_NAME_NOT_RESOLVED at https://dead.example")).toBe(true);
    expect(isTargetNavigationError("net::ERR_CONNECTION_REFUSED")).toBe(true);
    expect(isTargetNavigationError("net::ERR_CERT_AUTHORITY_INVALID")).toBe(true);
    expect(isTargetNavigationError("net::ERR_SSL_VERSION_OR_CIPHER_MISMATCH")).toBe(true);
  });

  test("does not classify timeouts or generic failures as target errors", () => {
    expect(isTargetNavigationError("page.goto: Timeout 30000ms exceeded")).toBe(false);
    expect(isTargetNavigationError("browser has been closed")).toBe(false);
    expect(isTargetNavigationError("Protocol error: target crashed")).toBe(false);
  });
});

describe("authWallRedirect redirect precision", () => {
  test("same auth-ish page without redirect is not flagged", () => {
    expect(authWallRedirect("https://example.com/login-help", "https://example.com/login-help")).toBe(false);
  });

  test("redirect into a generic signin path is flagged", () => {
    expect(authWallRedirect("https://example.com/article", "https://example.com/signin?next=/article")).toBe(true);
  });

  test("non-auth redirect target is not flagged", () => {
    expect(authWallRedirect("https://example.com/old", "https://example.com/new")).toBe(false);
  });
});


describe("isSelectorWaitTimeout", () => {
  test("selector waits are target-side, navigation timeouts are not", () => {
    // Navigation succeeded; the caller's selector never appeared — never
    // a service-health signal, so the endpoint must answer 422 not 504.
    expect(
      isSelectorWaitTimeout("Timeout 5000ms exceeded.\nCall log:\n  - waiting for locator('.paywall-content') to be visible"),
    ).toBe(true);
    expect(
      isSelectorWaitTimeout("Timeout 5000ms exceeded.\nCall log:\n  - navigating to \"https://x.co\", waiting until \"domcontentloaded\""),
    ).toBe(false);
    expect(isSelectorWaitTimeout("net::ERR_CONNECTION_REFUSED")).toBe(false);
  });
});

describe("isSelectorParseError", () => {
  test("malformed selectors are caller-input errors", () => {
    // A typo'd selector must never classify as a service failure — the
    // 500 path feeds the shared circuit, and three typo'd calls would
    // take capture down platform-wide.
    expect(
      isSelectorParseError('waitForSelector: Unexpected token "" while parsing css selector "[[[invalid". Did you mean to CSS.escape it?'),
    ).toBe(true);
    expect(isSelectorParseError("Timeout 5000ms exceeded. waiting for locator('.x')")).toBe(false);
    expect(isSelectorParseError("net::ERR_CONNECTION_REFUSED")).toBe(false);
  });
});

describe("target navigation error taxonomy", () => {
  test("network-level timeout errors are target-side", () => {
    // ERR_TIMED_OUT / ERR_CONNECTION_TIMED_OUT are kernel-level connect
    // expiry — specific evidence about the path to one target, unlike
    // wall-clock budget timeouts which stay conservatively 504 (spec §5.1).
    expect(isTargetNavigationError("page.goto: net::ERR_TIMED_OUT at https://dead.example/")).toBe(true);
    expect(isTargetNavigationError("page.goto: net::ERR_CONNECTION_TIMED_OUT at https://dead.example/")).toBe(true);
  });

  test("wall-clock playwright timeouts are not target navigation errors", () => {
    expect(isTargetNavigationError("page.goto: Timeout 8000ms exceeded.")).toBe(false);
  });

  test("timed_out strings do not trip the wall-clock timeout matcher", () => {
    // The 504 classifier keys on /timeout/i — ERR_TIMED_OUT must NOT
    // match it, or the 422 classification would never be reached.
    expect(/timeout/i.test("net::ERR_TIMED_OUT")).toBe(false);
    expect(/timeout/i.test("net::ERR_CONNECTION_TIMED_OUT")).toBe(false);
  });
});
