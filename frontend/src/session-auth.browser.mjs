// Run against a local Vite server; every API and company navigation is intercepted.
// PLAYWRIGHT_MODULE may point to an installed Playwright package outside this repo.
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");
const browser = await chromium.launch({ ...(process.env.QA_CHROMIUM_EXECUTABLE ? { executablePath: process.env.QA_CHROMIUM_EXECUTABLE } : { channel: "chrome" }), headless: true });
const localOrigin = process.env.QA_LOCAL_ORIGIN || "http://127.0.0.1:5178";
const origin = "https://lite.sy.soyoung.com";
const base = "/erzhuang-project";
const routes = ["/", "/h5/orgs/10001/monitor"];
const codes = ["session_idle_timeout", "session_absolute_timeout", "session_reauthentication_required"];
const user = { email: "test@example.invalid", username: "qa", display_name: "测试账号", role: "admin" };
const success = { enabled: true, authenticated: true, user };
let checked = 0;
let activeTest;

async function setup(path, options = {}) {
  const appOrigin = options.origin || origin;
  const context = await browser.newContext({ viewport: path === "/" ? { width: 1440, height: 900 } : { width: 390, height: 844 } });
  await context.routeWebSocket("**/*", (socket) => socket.close());
  const page = await context.newPage();
  page.setDefaultTimeout(10_000);
  const requests = [];
  const navigations = [];
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await context.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname.startsWith(`${base}/api/`)) {
      requests.push(url.pathname);
      const authPath = url.pathname.endsWith("/auth/me");
      if (authPath && options.networkFailure) return route.abort("failed");
      let status = authPath ? options.authStatus || 200 : 200;
      let body = authPath ? options.auth || success : {};
      if (url.pathname.endsWith("/auth/session-status")) {
        const response = options.statusResponse || { status: 401, body: { code: "session_idle_timeout" } };
        status = response.status;
        body = response.body;
      } else if (url.pathname.endsWith("/monitor-mode")) body = { mode: "nvr" };
      else if (url.pathname.endsWith("/cameras")) body = { store_name: "测试门店", cameras: [] };
      else if (url.pathname.endsWith("/stores")) body = { items: [], stores: [], cities: [], total: 0 };
      else if (url.pathname.endsWith("/users")) body = { users: [] };
      else if (url.pathname.endsWith("/audit-logs")) body = { items: [{ action: "auth.absolute_timeout", actor_display_name: "测试账号", created_at: "2026-09-07T08:00:00Z", result: "success" }], total: 1 };
      return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    }
    if (route.request().isNavigationRequest()) navigations.push(url.pathname + url.search);
    if (url.pathname === `${base}/logout` || url.pathname === `${base}/_/auth/callback`) {
      return route.fulfill({ contentType: "text/html", body: "<main>Intercepted auth navigation</main>" });
    }
    if (url.origin !== appOrigin) return route.abort();
    const response = await route.fetch({ url: localOrigin + url.pathname + url.search });
    return route.fulfill({ response });
  });
  await page.goto(appOrigin + base + path);
  activeTest = { page, context, requests, navigations, errors };
  return activeTest;
}

async function assertBlocked(page) {
  await page.locator(".auth-page").waitFor();
  assert.equal(await page.locator(".h5-camera-wall, .resource-store-list, .settings-tabs, .resource-store-detail").count(), 0);
}

try {
  for (const path of routes) {
    for (const networkFailure of [false, true]) {
      const test = await setup(path, { authStatus: 503, networkFailure });
      await assertBlocked(test.page);
      assert.match(await test.page.locator(".auth-copy").innerText(), /登录状态加载失败/);
      assert(test.requests.every((url) => url.endsWith("/auth/me")));
      assert.equal(test.navigations.length, 1);
      assert.deepEqual(test.errors, []);
      if (!networkFailure) await test.page.screenshot({ path: `/tmp/session-auth-${path === "/" ? "desktop" : "mobile"}.png` });
      await test.context.close();
      checked++;
    }

    for (const code of [...codes, "session_login_required"]) {
      const login_url = `${base}/_/auth/callback?return_to=h5`;
      const test = await setup(path, { authStatus: 401, auth: { code, login_url } });
      await test.page.waitForURL(code === "session_login_required" ? "**/_/auth/callback?*" : "**/logout?*");
      assert.equal(test.navigations.length, 2);
      if (code === "session_login_required") assert.equal(new URL(test.page.url()).searchParams.get("return_to"), path === "/" ? "h5" : base + path);
      else assert.equal(test.page.url(), `${origin}${base}/logout?reason=timeout`);
      assert(test.requests.every((url) => url.endsWith("/auth/me")));
      assert.deepEqual(test.errors, []);
      await test.context.close();
      checked++;
    }

    for (const code of [...codes, "session_login_required"]) {
      const test = await setup(path);
      await test.page.getByRole("button", { name: "退出登录" }).waitFor();
      await test.page.evaluate(() => {
        sessionStorage.setItem("erzhuang:idle-session-timeout-redirected", "1");
        sessionStorage.setItem("erzhuang:session-login-redirected", "1");
      });
      await test.page.route("**/api/h5/nvr-monitor/orgs/10001/cameras", (route) => route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ code }) }));
      await test.page.evaluate(async () => {
        const { nvrLabApi } = await import("/erzhuang-project/src/api-nvr-lab.ts");
        await nvrLabApi.listCameras("10001").catch(() => {});
      });
      await assertBlocked(test.page);
      assert.equal(test.navigations.length, 1);
      await test.page.getByRole("button", { name: "使用公司 SSO 登录" }).click();
      await test.page.waitForURL(code === "session_login_required" ? (url) => url.pathname.endsWith("/_/auth/callback") : "**/logout?*");
      assert.deepEqual(test.errors, []);
      await test.context.close();
      checked++;
    }

    for (const status of [401, 503]) {
      const test = await setup(path, {
        auth: { ...success, session: { idle_remaining_ms: 1200, absolute_remaining_ms: 2000 } },
        statusResponse: { status, body: status === 401 ? { code: "session_absolute_timeout" } : { error: "unavailable" } },
      });
      await test.page.getByRole("button", { name: "退出登录" }).waitFor();
      if (status === 401) {
        await test.page.waitForURL("**/logout?*");
        assert.equal(test.page.url(), `${origin}${base}/logout?reason=timeout`);
      } else await assertBlocked(test.page);
      assert.equal(test.requests.filter((url) => url.endsWith("/session-status")).length, 1);
      if (status === 503) assert.equal(test.navigations.length, 1);
      assert.deepEqual(test.errors, []);
      await test.context.close();
      checked++;
    }
  }

  const destination = `${base}/h5/orgs/10001/monitor`;
  // Intercept both company origins. Simulate a completed QR login by visiting
  // exactly the gateway's from_uri in the same tab, with or without its storage.
  const production = "https://lite.soyoung.com";
  for (const keepTabState of [true, false]) {
    const options = { origin: production, authStatus: 401, auth: { code: "session_idle_timeout" } };
    const deepLink = `${destination}?tab=playback#time`;
    const test = await setup(deepLink.slice(base.length), options);
    await test.page.waitForURL("**/logout?*");
    assert.equal(test.page.url(), `${production}${base}/logout?reason=timeout`);
    // The local Go handler's 302 is covered by TestTimeoutLogoutBuildsProjectReturnWithoutNestedRedirect.
    const entry = `${production}${base}/`;
    const key = "erzhuang:pending-auth-return-path";
    assert.equal(await test.page.evaluate((k) => sessionStorage.getItem(k), key), deepLink);
    if (!keepTabState) await test.page.evaluate((k) => sessionStorage.removeItem(k), key);
    options.authStatus = 200;
    options.auth = success;
    await test.page.goto(entry, { waitUntil: "commit" });
    await test.page.waitForURL(keepTabState ? production + deepLink : entry);
    await test.page.getByRole("button", { name: "退出登录" }).waitFor();
    assert.equal(await test.page.evaluate((k) => sessionStorage.getItem(k), key), null);
    assert.deepEqual(test.errors, []);
    await test.context.close();
    checked++;
  }

  const returned = await setup(`/?return_to=${encodeURIComponent(destination)}`);
  await returned.page.waitForURL(`${origin}${destination}`);
  await returned.page.getByRole("button", { name: "退出登录" }).waitFor();
  await returned.page.screenshot({ path: "/tmp/session-auth-return.png" });
  await returned.page.getByRole("button", { name: "退出登录" }).click();
  await returned.page.waitForURL("**/logout?*");
  const jointLogout = new URL(new URL(returned.page.url()).searchParams.get("redirect"));
  assert.equal(jointLogout.searchParams.get("from_uri"), `https://lite.sy.soyoung.com${destination}`);
  assert.deepEqual(returned.errors, []);
  await returned.context.close();
  checked++;

  const gatewayDroppedReturn = await setup("/");
  await gatewayDroppedReturn.page.getByRole("button", { name: "系统设置" }).waitFor();
  await gatewayDroppedReturn.page.evaluate((path) => {
    sessionStorage.setItem("erzhuang:pending-auth-return-path", path);
  }, destination);
  const restored = gatewayDroppedReturn.page.waitForURL(`${origin}${destination}`);
  await gatewayDroppedReturn.page.reload().catch((error) => {
    if (!String(error).includes("ERR_ABORTED")) throw error;
  });
  await restored;
  assert.deepEqual(gatewayDroppedReturn.errors, []);
  await gatewayDroppedReturn.context.close();
  checked++;

  const audit = await setup("/");
  await audit.page.getByRole("button", { name: "系统设置" }).click();
  await audit.page.getByRole("button", { name: "操作日志", exact: true }).click();
  await audit.page.getByRole("cell", { name: "登录满8小时失效" }).waitFor();
  await audit.page.getByLabel("操作类型").selectOption("auth.absolute_timeout");
  await audit.page.screenshot({ path: "/tmp/session-auth-audit.png" });
  assert.deepEqual(audit.errors, []);
  await audit.context.close();
  checked++;
  console.log(`PASS: ${checked} browser cases (desktop + H5, callback/logout, global invalidation, deadlines, fail-closed, audit).`);
} catch (error) {
  if (activeTest && !activeTest.page.isClosed()) {
    console.error({ checked, url: activeTest.page.url(), requests: activeTest.requests, errors: activeTest.errors, body: await activeTest.page.locator("body").innerText() });
    await activeTest.page.screenshot({ path: "/tmp/session-auth-failure.png" });
  }
  throw error;
} finally {
  await browser.close();
}
