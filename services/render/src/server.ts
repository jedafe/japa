// Render service — minimal headless renderer implementing the Go
// RenderFetcher's POST /render contract
// (internal/intelligence/fetcher/render.go) plus the editorial
// screenshot contract (spec 2026-12-31-content-imagery §5.1):
//
//   POST /render  {url, wait_selector?, timeout_ms?, a11y?, stealth?,
//                  solve?, proxy_group?, session_id?}
//   → 200 {html, a11y_text?, final_url, wall_detected}
//   → 400 bad request            (caller does not count the circuit)
//   → 500/503/504 render failure (feeds jc:intel:render:circuit)
//
//   POST /screenshot {url, wait_selector?, timeout_ms?, viewport_width?,
//                     viewport_height?, full_page?, format?, quality?}
//   → 200 {image_base64, final_url, width, height, captured_at,
//          wall_detected} — wall_detected:true carries NO image bytes
//   → 400/5xx same circuit semantics as /render
//   GET /healthz → 200
//
// Anti-bot semantics (mirrors the Go contract):
//   - stealth / solve / proxy_group / session_id arrive only when the
//     channel's bypass_policy is "auto" — the service honors them as
//     given but never escalates on its own.
//   - solve:"auto" grants a bounded challenge-settle wait
//     (RENDER_SOLVE_WAIT_MS): non-interactive challenges (Cloudflare
//     managed, DataDome) often pass on their own. If the page is still a
//     wall afterward the response carries wall_detected:true — the
//     service never fabricates a pass, and real CAPTCHA solving needs an
//     external provider (not wired here).
//
// Env: RENDER_PORT (8300), RENDER_AUTH_TOKEN (Bearer, unset = open —
// internal network only), RENDER_MAX_CONCURRENCY (4), RENDER_MAX_SESSIONS
// (64), RENDER_SESSION_TTL_MS (900000), RENDER_SOLVE_WAIT_MS (12000),
// RENDER_PROXY_<GROUP> (proxy URL per group).
//
// Ref: docs/superpowers/specs/2026-09-20-intel-channels-curation-design.md
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { BrowserPool } from "./browser.ts";
import { isPrivateLiteral, resolvesToPrivate } from "./guard.ts";
import { detectWall } from "./wall.ts";
import { authWallRedirect, imageDimensions, isTargetNavigationError,
  isSelectorParseError,
  isSelectorWaitTimeout, MAX_FULL_PAGE_HEIGHT, normalizeScreenshotParams, scalarTypeError, withBudget } from "./screenshot.ts";

const PORT = intEnv("RENDER_PORT", 8300);
const AUTH_TOKEN = process.env.RENDER_AUTH_TOKEN || "";
const MAX_CONCURRENCY = intEnv("RENDER_MAX_CONCURRENCY", 4);
const SESSION_TTL_MS = intEnv("RENDER_SESSION_TTL_MS", 15 * 60 * 1000);
const SOLVE_WAIT_MS = intEnv("RENDER_SOLVE_WAIT_MS", 12 * 1000);
const MAX_SESSIONS = intEnv("RENDER_MAX_SESSIONS", 64);
const MAX_TIMEOUT_MS = 120_000;
// MIN_USEFUL_CAPTURE_MS is the smallest budget a capture can do any
// work in — one navigation plus one rasterization. Below it, starting
// is strictly waste.
const MIN_USEFUL_CAPTURE_MS = 2_000;
const MAX_BODY_BYTES = 64 * 1024;

interface RenderRequest {
  url: string;
  wait_selector?: string;
  timeout_ms?: number;
  a11y?: boolean;
  stealth?: boolean;
  solve?: string;
  proxy_group?: string;
  session_id?: string;
}

// Semaphore — render slots are bounded so a crawl burst cannot fork-bomb
// chromium contexts.
class Semaphore {
  private held = 0;
  private queue: (() => void)[] = [];

  constructor(private readonly max: number) {}

  // acquire resolves a release func, or null when the wait queue itself
  // is saturated — an unbounded queue would let a crawl burst pile
  // dead-on-arrival requests in memory.
  async acquire(): Promise<(() => void) | null> {
    if (this.held < this.max) {
      this.held++;
      return () => this.release();
    }

    if (this.queue.length >= this.max * 8) {
      return null;
    }

    return new Promise((resolve) => {
      this.queue.push(() => {
        this.held++;
        resolve(() => this.release());
      });
    });
  }

  private release(): void {
    this.held--;
    const next = this.queue.shift();
    if (next) next();
  }
}

const pool = new BrowserPool(SESSION_TTL_MS, MAX_SESSIONS);
const sem = new Semaphore(MAX_CONCURRENCY);

function intEnv(name: string, fallback: number): number {
  const v = parseInt(process.env[name] || "", 10);
  return Number.isFinite(v) && v > 0 ? v : fallback;
}

function json(res: ServerResponse, status: number, body: unknown): void {
  const data = JSON.stringify(body);
  res.writeHead(status, { "content-type": "application/json" });
  res.end(data);
}

// isPrivateLiteral lives in guard.ts — shared with the route interceptor
// that guards subresources/redirects inside the browser.

async function render(req: RenderRequest): Promise<{ status: number; body: unknown }> {
  let target: URL;
  try {
    target = new URL(req.url);
    if (target.protocol !== "http:" && target.protocol !== "https:") throw new Error("scheme");
    if (target.username || target.password) throw new Error("credentials");
  } catch {
    return { status: 400, body: { error: "url must be an http(s) URL without credentials" } };
  }

  if (isPrivateLiteral(target.hostname)) {
    return { status: 400, body: { error: "url must not target a private address" } };
  }

  // DNS layer: a public hostname resolving to a private address is
  // rejected before a render slot is spent (route interception applies
  // the same check to redirects/subresources).
  if (await resolvesToPrivate(target.hostname)) {
    return { status: 400, body: { error: "url must not target a private address" } };
  }

  const scalarErr = scalarTypeError(req);
  if (scalarErr) {
    return { status: 400, body: { error: scalarErr } };
  }

  const timeoutMs = Math.min(Math.max(req.timeout_ms || 30_000, 1_000), MAX_TIMEOUT_MS);
  const release = await sem.acquire();

  if (!release) {
    return { status: 503, body: { error: "render queue saturated" } };
  }

  try {
    const { ctx, owned } = await pool.context({
      stealth: req.stealth === true,
      proxyGroup: req.proxy_group || undefined,
      sessionId: req.session_id || undefined,
    });

    try {
      const page = await ctx.newPage();
      try {
        await page.goto(req.url, { waitUntil: "domcontentloaded", timeout: timeoutMs });

        if (req.wait_selector) {
          await page.waitForSelector(req.wait_selector, { timeout: timeoutMs }).catch(() => {});
        }

        // Let late-loading JS settle briefly — SPA shells paint after
        // domcontentloaded.
        await page.waitForTimeout(500).catch(() => {});

        let html = await withBudget(page.content(), timeoutMs);
        let wall = detectWall(html);

        // solve:"auto" — bounded settle wait for non-interactive
        // challenges to pass on their own.
        if (wall && req.solve === "auto") {
          const deadline = Date.now() + SOLVE_WAIT_MS;
          while (Date.now() < deadline) {
            await page.waitForTimeout(1000);
            html = await withBudget(page.content(), timeoutMs).catch(() => html);
            wall = detectWall(html);
            if (!wall) break;
          }
        }

        const out: Record<string, unknown> = {
          final_url: page.url(),
          wall_detected: wall !== null,
        };

        if (req.a11y) {
          out.a11y_text = await a11yText(page);
        } else {
          out.html = html;
        }

        return { status: 200, body: out };
      } finally {
        await page.close().catch(() => {});
      }
    } finally {
      if (owned) await ctx.close().catch(() => {});
    }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);

    if (isSelectorParseError(msg)) {
      // The caller's selector is malformed — a bad request exactly like
      // a malformed URL, deliberately outside all circuit accounting.
      return { status: 400, body: { error: msg } };
    }

    if (/timeout/i.test(msg) && !isSelectorWaitTimeout(msg)) {
      // Ambiguous — the target may be slow or the service network
      // constrained — so navigation timeouts stay conservative
      // circuit-feeding 5xx.
      return { status: 504, body: { error: msg } };
    }

    if (isSelectorWaitTimeout(msg)) {
      // The page navigated fine — the service is healthy — and only the
      // caller-requested selector never appeared: target-content failure.
      return { status: 422, body: { error: msg } };
    }

    if (isTargetNavigationError(msg)) {
      // DNS failure, connection refused/reset, unreachable host, invalid
      // certificate: the TARGET cannot be navigated — that says nothing
      // about service health, so it must never feed the shared circuit.
      return { status: 422, body: { error: msg } };
    }

    return { status: 500, body: { error: msg } };
  } finally {
    release();
  }
}


interface ScreenshotRequest {
  url: string;
  wait_selector?: string;
  timeout_ms?: number;
  viewport_width?: number;
  viewport_height?: number;
  full_page?: boolean;
  format?: string;
  quality?: number;
}

// captureScreenshot implements the POST /screenshot contract (spec
// 2026-12-31-content-imagery §5.1) — editorial captures of real pages for
// instructional content imagery. Unlike /render there are deliberately
// NO anti-bot escalation fields: stealth/solve/proxy/session never apply
// to editorial capture, every capture is an anonymous fresh context, and
// a page that walls the honest capture is simply not captured.
async function captureScreenshot(req: ScreenshotRequest): Promise<{ status: number; body: unknown }> {
  let target: URL;
  try {
    target = new URL(req.url);
    if (target.protocol !== "http:" && target.protocol !== "https:") throw new Error("scheme");
    if (target.username || target.password) throw new Error("credentials");
  } catch {
    return { status: 400, body: { error: "url must be an http(s) URL without credentials" } };
  }

  if (isPrivateLiteral(target.hostname)) {
    return { status: 400, body: { error: "url must not target a private address" } };
  }

  if (await resolvesToPrivate(target.hostname)) {
    return { status: 400, body: { error: "url must not target a private address" } };
  }

  const scalarErr = scalarTypeError(req);
  if (scalarErr) {
    return { status: 400, body: { error: scalarErr } };
  }

  const norm = normalizeScreenshotParams(req);
  if (!norm.params) {
    return { status: 400, body: { error: norm.error } };
  }

  const params = norm.params;
  const timeoutMs = Math.min(Math.max(req.timeout_ms || 30_000, 1_000), MAX_TIMEOUT_MS);
  // A budget too small at admission is a caller input error, not
  // saturation (spec §5.1): retrying the identical request never helps,
  // so it is 400 — only budget eaten by queue wait is 503. Rejecting
  // here also keeps the impossible-budget request out of the semaphore
  // entirely — it was never going to produce pixels.
  if (timeoutMs < MIN_USEFUL_CAPTURE_MS) {
    return { status: 400, body: { error: `timeout_ms below the minimum useful capture budget (${MIN_USEFUL_CAPTURE_MS}ms) — a navigation plus one rasterization cannot fit; raise the budget` } };
  }
  // timeout_ms is the TOTAL capture budget (spec §5.1) — navigation,
  // selector wait, settle, and rasterization share it. Per-phase timeouts
  // would let the service outlive the Go client's deadline by up to 3×,
  // turning slow-but-viable captures into phantom service failures that
  // feed the shared circuit. Each phase receives the remaining budget.
  const deadline = Date.now() + timeoutMs;
  // Strict total budget (spec §5.1): no phase receives overrun time
  // beyond the deadline. The 1ms floor exists only because playwright
  // treats timeout:0 as "no timeout" — it is a transport mechanic,
  // never a budget grant. An exhausted budget fails the in-flight
  // phase immediately; borderline success borrowed from overrun time
  // is exactly what the total-budget contract forbids.
  const remaining = (): number => Math.max(deadline - Date.now(), 1);
  const release = await sem.acquire();

  if (!release) {
    return { status: 503, body: { error: "render queue saturated" } };
  }

  // Doomed captures never start: queue time is budget time (the
  // caller's deadline ticks while the request waits), so a request
  // whose remaining budget cannot even cover a navigation plus a
  // rasterization is rejected here instead of burning a render slot
  // on guaranteed failure — the slot passes to the next waiter.
  if (remaining() < MIN_USEFUL_CAPTURE_MS) {
    release();
    return { status: 503, body: { error: "capture budget exhausted in queue — render service saturated" } };
  }

  try {
    // Anonymous owned context always — no stealth, no proxy group, no
    // session reuse (the pool receives no escalation options at all).
    const { ctx, owned } = await pool.context({});

    try {
      const page = await ctx.newPage();
      try {
        await page.setViewportSize({ width: params.viewportWidth, height: params.viewportHeight });
        await page.goto(req.url, { waitUntil: "domcontentloaded", timeout: remaining() });

        if (req.wait_selector) {
          // The selector wait is a HARD contract when the caller asks for
          // it: a capture missing the requested element is silently wrong
          // imagery, worse than an honest failure. The wait gets the
          // remaining budget minus a raster reserve — it must not starve
          // the capture it precedes — and its timeout propagates as a
          // target-content failure (422), never a service failure.
          // The rasterization reserve keeps the wait from starving the
          // capture it precedes — but never grants time beyond the deadline.
          const selectorBudget = Math.max(remaining() - 4_000, 1);
          await page.waitForSelector(req.wait_selector, { timeout: selectorBudget });
        }

        // Settle is part of the budget, capped so a nearly-exhausted
        // deadline still leaves rasterization a share.
        await page.waitForTimeout(Math.min(500, remaining() / 4)).catch(() => {});

        // Wall scan on the rendered DOM — a capture of a CAPTCHA wall or
        // bot challenge is garbage imagery. The response carries
        // wall_detected with NO image bytes: the contract is that walled
        // pages are never ingestible, so shipping the bytes would only
        // invite misuse.
        const html = await withBudget(page.content(), remaining()).catch(() => "");

        if (html && detectWall(html)) {
          return { status: 200, body: { final_url: page.url(), wall_detected: true } };
        }

        // Auth-wall redirect scan — a navigation that landed in a login
        // interstitial means the cited content is not anonymously visible,
        // which is the same editorial fact as a bot wall: no capture.
        // DOM wall signatures miss these because the interstitial is a
        // real page, not a challenge.
        if (authWallRedirect(req.url, page.url())) {
          return { status: 200, body: { final_url: page.url(), wall_detected: true } };
        }

        // Full-page capture is a viewport resize, NOT playwright's
        // fullPage+clip: a clip crops only after the full unbounded page
        // has been rasterized, so very tall pages (infinite scroll,
        // long articles) blow past every timeout before the clip ever
        // applies. Resizing the viewport to min(content height, cap)
        // makes the raster work proportional to the cap by construction —
        // and is what chromium's captureBeyondViewport does internally
        // anyway, minus the unbounded height.
        let shot: Buffer;

        if (params.fullPage) {
          const contentHeight = await withBudget(
            page.evaluate(() =>
              Math.max(
                document.body?.scrollHeight ?? 0,
                document.documentElement?.scrollHeight ?? 0,
              ),
            ),
            remaining(),
          ).catch(() => 0);

          if (contentHeight > 0) {
            const targetHeight = Math.min(Math.max(contentHeight, params.viewportHeight), MAX_FULL_PAGE_HEIGHT);

            if (targetHeight !== params.viewportHeight) {
              await page.setViewportSize({ width: params.viewportWidth, height: targetHeight });
              // Layout and lazy content need a beat after the resize.
              await page.waitForTimeout(Math.min(250, remaining() / 4)).catch(() => {});
            }

            shot = await page.screenshot({
              type: params.format,
              quality: params.format === "jpeg" ? params.quality : undefined,
              timeout: remaining(),
            });
          } else {
            // Measurement failed (broken page context) — best-effort
            // native capture rather than failing the request outright.
            shot = await page.screenshot({
              type: params.format,
              quality: params.format === "jpeg" ? params.quality : undefined,
              fullPage: true,
              timeout: remaining(),
            });
          }
        } else {
          shot = await page.screenshot({
            type: params.format,
            quality: params.format === "jpeg" ? params.quality : undefined,
            timeout: remaining(),
          });
        }

        const dims = imageDimensions(shot, params.format);
        const capturedAt = new Date().toISOString();

        return {
          status: 200,
          body: {
            image_base64: shot.toString("base64"),
            final_url: page.url(),
            width: dims?.width ?? params.viewportWidth,
            height: dims?.height ?? params.viewportHeight,
            captured_at: capturedAt,
            wall_detected: false,
          },
        };
      } finally {
        await page.close().catch(() => {});
      }
    } finally {
      if (owned) await ctx.close().catch(() => {});
    }
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);

    if (isSelectorParseError(msg)) {
      // The caller's selector is malformed — a bad request exactly like
      // a malformed URL, deliberately outside all circuit accounting.
      return { status: 400, body: { error: msg } };
    }

    if (/timeout/i.test(msg) && !isSelectorWaitTimeout(msg)) {
      // Ambiguous — the target may be slow or the service network
      // constrained — so navigation timeouts stay conservative
      // circuit-feeding 5xx.
      return { status: 504, body: { error: msg } };
    }

    if (isSelectorWaitTimeout(msg)) {
      // The page navigated fine — the service is healthy — and only the
      // caller-requested selector never appeared: target-content failure.
      return { status: 422, body: { error: msg } };
    }

    if (isTargetNavigationError(msg)) {
      // DNS failure, connection refused/reset, unreachable host, invalid
      // certificate: the TARGET cannot be navigated — that says nothing
      // about service health, so it must never feed the shared circuit.
      return { status: 422, body: { error: msg } };
    }

    return { status: 500, body: { error: msg } };
  } finally {
    release();
  }
}


// a11yText serializes the accessibility tree when available, falling back
// to rendered innerText — the contract's a11y_text is a text extraction
// surface, not a strict AX audit.
async function a11yText(page: import("playwright-core").Page): Promise<string> {
  try {
    const snapshot = await page.accessibility.snapshot();
    if (snapshot) return serializeAx(snapshot).trim();
  } catch {
    // fall through to innerText
  }

  return page.locator("body").innerText().catch(() => "");
}

interface AxNode {
  role?: string;
  name?: string;
  value?: string | number;
  children?: AxNode[];
}

function serializeAx(node: AxNode, depth = 0): string {
  const parts: string[] = [];
  const label = [node.role, node.name].filter(Boolean).join(": ");
  if (label) parts.push("  ".repeat(depth) + label);
  if (node.value !== undefined) parts.push("  ".repeat(depth) + String(node.value));
  for (const c of node.children || []) parts.push(serializeAx(c, depth + 1));
  return parts.filter(Boolean).join("\n");
}

function readBody(req: IncomingMessage): Promise<string> {
  return new Promise((resolve, reject) => {
    let size = 0;
    const chunks: Buffer[] = [];
    req.on("data", (c: Buffer) => {
      size += c.length;
      if (size > MAX_BODY_BYTES) {
        reject(new Error("body too large"));
        req.destroy();
        return;
      }
      chunks.push(c);
    });
    req.on("end", () => resolve(Buffer.concat(chunks).toString("utf8")));
    req.on("error", reject);
  });
}

const server = createServer(async (req, res) => {
  try {
    if (req.method === "GET" && req.url === "/healthz") {
      json(res, 200, { ok: true });
      return;
    }

    if (AUTH_TOKEN && req.headers.authorization !== `Bearer ${AUTH_TOKEN}`) {
      json(res, 401, { error: "unauthorized" });
      return;
    }

    if (req.method === "POST" && req.url === "/render") {
      let parsed: RenderRequest;
      try {
        parsed = JSON.parse(await readBody(req));
      } catch {
        json(res, 400, { error: "invalid JSON body" });
        return;
      }

      if (!parsed || typeof parsed.url !== "string") {
        json(res, 400, { error: "url is required" });
        return;
      }

      const out = await render(parsed);
      json(res, out.status, out.body);
      return;
    }

    if (req.method === "POST" && req.url === "/screenshot") {
      let parsed: ScreenshotRequest;
      try {
        parsed = JSON.parse(await readBody(req));
      } catch {
        json(res, 400, { error: "invalid JSON body" });
        return;
      }

      if (!parsed || typeof parsed.url !== "string") {
        json(res, 400, { error: "url is required" });
        return;
      }

      const out = await captureScreenshot(parsed);
      json(res, out.status, out.body);
      return;
    }

    json(res, 404, { error: "not found" });
  } catch (err) {
    json(res, 500, { error: err instanceof Error ? err.message : "internal error" });
  }
});

async function main(): Promise<void> {
  await pool.start();
  server.listen(PORT, () => {
    console.log(`render service listening on :${PORT}`);
  });

  const shutdown = async () => {
    server.close();
    await pool.stop();
    process.exit(0);
  };

  process.on("SIGTERM", shutdown);
  process.on("SIGINT", shutdown);
}

main().catch((err) => {
  console.error("render service failed to start:", err);
  process.exit(1);
});
