// Screenshot parameter normalization + capture-image dimension reading
// for the POST /screenshot contract (spec 2026-12-31-content-imagery
// §5.1). Pure functions — the endpoint in server.ts owns all browser
// interaction so these stay unit-testable without chromium.

export const DEFAULT_VIEWPORT_WIDTH = 1440;
export const DEFAULT_VIEWPORT_HEIGHT = 900;
export const MIN_VIEWPORT_WIDTH = 320;
export const MAX_VIEWPORT_WIDTH = 1920;
export const MIN_VIEWPORT_HEIGHT = 200;
export const MAX_VIEWPORT_HEIGHT = 4000;
// Full-page captures are height-capped so a runaway infinite-scroll page
// cannot produce a 50MB PNG. 8000 CSS px covers any real portal page
// while bounding memory inside chromium's captureBeyondViewport.
export const MAX_FULL_PAGE_HEIGHT = 8000;

export interface ScreenshotParams {
  viewportWidth: number;
  viewportHeight: number;
  fullPage: boolean;
  format: "png" | "jpeg";
  quality: number;
}

export interface ScreenshotRaw {
  viewport_width?: unknown;
  viewport_height?: unknown;
  full_page?: unknown;
  format?: unknown;
  quality?: unknown;
}

function clampInt(v: unknown, fallback: number, min: number, max: number): number {
  const n = typeof v === "number" ? v : typeof v === "string" ? parseInt(v, 10) : NaN;
  if (!Number.isFinite(n)) return fallback;
  return Math.min(Math.max(Math.round(n), min), max);
}

// normalizeScreenshotParams validates enum-like fields strictly (unknown
// formats are a caller bug and deserve a 400, not a silent substitution)
// while clamping numeric fields into their supported ranges — mirroring
// the render endpoint's timeout clamping posture.
export function normalizeScreenshotParams(raw: ScreenshotRaw): { params?: ScreenshotParams; error?: string } {
  let format: "png" | "jpeg" = "png";
  if (raw.format !== undefined && raw.format !== null && raw.format !== "") {
    if (raw.format !== "png" && raw.format !== "jpeg") {
      return { error: "format must be png or jpeg" };
    }
    format = raw.format;
  }

  return {
    params: {
      viewportWidth: clampInt(raw.viewport_width, DEFAULT_VIEWPORT_WIDTH, MIN_VIEWPORT_WIDTH, MAX_VIEWPORT_WIDTH),
      viewportHeight: clampInt(raw.viewport_height, DEFAULT_VIEWPORT_HEIGHT, MIN_VIEWPORT_HEIGHT, MAX_VIEWPORT_HEIGHT),
      fullPage: raw.full_page === true,
      format,
      quality: clampInt(raw.quality, 80, 1, 100),
    },
  };
}

// imageDimensions reads the pixel dimensions out of captured bytes —
// PNG via the IHDR header, JPEG by scanning for a start-of-frame marker.
// The Go ingestion side stores width/height on the media row, so the
// capture contract reports real dimensions rather than requested ones
// (full-page captures can differ from the viewport in both axes).
export function imageDimensions(buf: Buffer, format: "png" | "jpeg"): { width: number; height: number } | null {
  if (format === "png") {
    // 8-byte signature + 4-byte length + "IHDR" + width/height big-endian.
    if (buf.length < 24 || buf.readUInt32BE(12) !== 0x49484452) return null;
    return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
  }

  // JPEG: walk markers until a start-of-frame (SOF0-SOF15 except DHT/DAC
  // 0xC4/0xCC) carrying height+width.
  if (buf.length < 4 || buf[0] !== 0xff || buf[1] !== 0xd8) return null;

  let off = 2;
  while (off + 9 < buf.length) {
    if (buf[off] !== 0xff) {
      off++;
      continue;
    }

    const marker = buf[off + 1];

    if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
      return { height: buf.readUInt16BE(off + 5), width: buf.readUInt16BE(off + 7) };
    }

    if (marker === 0xd8 || marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) {
      off += 2; // stand-alone markers carry no length
      continue;
    }

    const len = buf.readUInt16BE(off + 2);
    if (len < 2) return null;
    off += 2 + len;
  }

  return null;
}

// AUTH_WALL_HOST_PATHS are well-known login-interstitial locations by
// host — the platforms whose auth redirects never carry a "/login" path
// shape the generic matcher would catch.
const AUTH_WALL_HOST_PATHS: [RegExp, RegExp][] = [
  [/^(www\.)?linkedin\.com$/i, /^\/authwall/i],
  [/^(www\.)?facebook\.com$/i, /^\/login/i],
  [/^(www\.)?instagram\.com$/i, /^\/accounts\/login/i],
  [/^(www\.)?(x|twitter)\.com$/i, /^\/i\/flow\/login/i],
];

// GENERIC_AUTH_PATH matches the common login/signin interstitial path
// shapes on any host.
const GENERIC_AUTH_PATH = /^\/(login|signin|sign-in|sign_in|auth|authwall|log-in)(\/|$)/i;

function isAuthPath(host: string, path: string): boolean {
  for (const [hostRe, pathRe] of AUTH_WALL_HOST_PATHS) {
    if (hostRe.test(host) && pathRe.test(path)) return true;
  }

  return GENERIC_AUTH_PATH.test(path);
}

// authWallRedirect reports whether navigation was redirected INTO a login
// or auth interstitial — the requested page was not itself an auth path,
// but the final landed page is. A capture of a login wall is never valid
// editorial imagery: the content the article cites is not anonymously
// visible, which is exactly the "wall means no capture" posture the
// contract encodes for bot walls. Deliberately redirect-only: a caller
// who explicitly targets a login page asked for that page, and a page
// that happens to live at an auth-ish path without a redirect is captured
// as-is.
export function authWallRedirect(requestedURL: string, finalURL: string): boolean {
  let requested: URL;
  let final: URL;

  try {
    requested = new URL(requestedURL);
    final = new URL(finalURL);
  } catch {
    return false;
  }

  if (isAuthPath(requested.hostname, requested.pathname)) return false;

  // The final page is an auth interstitial and the requested page was
  // not — the two cannot be the same URL, so reaching here means the
  // navigation was redirected into the wall.
  return isAuthPath(final.hostname, final.pathname);
}

// TARGET_NAVIGATION_ERROR matches chromium's net-error strings for
// failures inherent to the target host rather than the render service —
// DNS, refused/reset connections, unreachable addresses, certificate
// validity, and the target server's own behavior (redirect loops,
// malformed or oversized responses, broken encoding or framing,
// chromium-blocked ports). Over TLS, in-transit corruption is
// cryptographically impossible, so framing/decoding errors can only
// originate at the target. Playwright surfaces them inside the goto
// error message as "net::ERR_*". A target that cannot be navigated
// says nothing about service health, so the endpoint answers 422 and
// the failure never feeds the shared circuit.

const TARGET_NAVIGATION_ERROR = /net::ERR_(NAME_NOT_RESOLVED|CONNECTION_REFUSED|CONNECTION_RESET|CONNECTION_CLOSED|ADDRESS_UNREACHABLE|HOST_UNREACHABLE|NETWORK_UNREACHABLE|CERT_|SSL_|ABORTED|EMPTY_RESPONSE|INVALID_URL|TIMED_OUT|CONNECTION_TIMED_OUT|TOO_MANY_REDIRECTS|INVALID_RESPONSE|RESPONSE_HEADERS_TOO_BIG|CONTENT_DECODING_FAILED|CONTENT_LENGTH_MISMATCH|INCOMPLETE_CHUNKED_ENCODING|HTTP2_PROTOCOL_ERROR|UNSAFE_PORT)/i;

export function isTargetNavigationError(msg: string): boolean {
  return TARGET_NAVIGATION_ERROR.test(msg);
}

// isSelectorParseError identifies malformed caller selectors — playwright
// rejects them at parse time ("Unexpected token ... while parsing css
// selector"). That is caller input, not service health and not target
// content: the endpoint answers 400 exactly like a malformed URL, and
// the failure never feeds the shared circuit.
export function isSelectorParseError(msg: string): boolean {
  return /parsing css selector|not a valid selector/i.test(msg);
}

// withBudget races a page operation against the remaining capture budget.
// playwright cannot time out main-thread-dependent calls (evaluate,
// content): a page whose JS never yields starves them forever, and because
// the await never settles the finally-blocks downstream never run — the
// page, the context, and the render slot leak permanently. Since the pool
// is shared, a handful of broken-but-public pages is a service outage.
// The race rejects once the budget is gone, so the await always settles,
// cleanup always runs, and the orphaned operation dies with the page it
// hung on. Ordinary rejections propagate unchanged — callers keep their
// existing catch fallbacks; only the infinite-hang case changes behavior.
export async function withBudget<T>(p: Promise<T>, ms: number): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const bail = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(
      () => reject(new Error("page operation exceeded the remaining capture budget — the target main thread is not responding")),
      Math.max(ms, 1),
    );
  });
  try {
    return await Promise.race([p, bail]);
  } finally {
    if (timer) clearTimeout(timer);
  }
}

// scalarTypeError rejects type-confused scalar inputs before any math
// touches them. JSON carries no type guarantees: a non-numeric timeout_ms
// coerces through Math.max to NaN, and because NaN comparisons are always
// false every budget check downstream would silently pass — the strict
// total-budget contract void, the deadline NaN, playwright handed garbage.
// A non-string wait_selector is the same class: it reaches playwright and
// its type error is indistinguishable from a service fault downstream.
// Garbage input is a 400 exactly like a malformed URL — it must be caught
// here, at the boundary, where the caller's mistake is still knowable.
export function scalarTypeError(req: { timeout_ms?: unknown; wait_selector?: unknown }): string | null {
  if (req.timeout_ms !== undefined && req.timeout_ms !== null &&
      (typeof req.timeout_ms !== "number" || !Number.isFinite(req.timeout_ms))) {
    return "timeout_ms must be a finite number";
  }
  if (req.wait_selector !== undefined && req.wait_selector !== null && typeof req.wait_selector !== "string") {
    return "wait_selector must be a string";
  }
  return null;
}

// isSelectorWaitTimeout identifies wait_selector timeouts: navigation
// already SUCCEEDED (the page loaded, the service is provably healthy)
// and only the caller-requested selector never appeared — a property of
// the target page's content, never of render-service health. Distinct
// from goto timeouts, which stay ambiguous (slow target vs constrained
// service network) and remain conservative circuit-feeding 5xx.
export function isSelectorWaitTimeout(msg: string): boolean {
  return /timeout/i.test(msg) && /waiting for (locator|selector)/i.test(msg);
}
