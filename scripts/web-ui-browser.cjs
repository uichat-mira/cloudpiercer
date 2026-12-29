// Invoked by the opt-in Go fixture. No production credential or endpoint.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const { chromium } = require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const [origin, code, fingerprint, out] = process.argv.slice(2);
(async () => {
  const profile = await fs.mkdtemp(path.join(os.tmpdir(), "cloudpiercer-install-"));
  let installContext;
  try {
    installContext = await chromium.launchPersistentContext(profile, {executablePath: process.env.CLOUDPIERCER_CHROME, headless:true,viewport:{width:390,height:844},hasTouch:true,isMobile:true});
    const page = installContext.pages()[0] || await installContext.newPage();
    await page.goto(origin);
    const cdp = await installContext.newCDPSession(page);
    const appManifest = await cdp.send("Page.getAppManifest");
    assert.ok(appManifest.url.endsWith("/brand/cloudpiercer/site.webmanifest"));
    assert.deepEqual(appManifest.errors,[]);
    const installability = await cdp.send("Page.getInstallabilityErrors");
    assert.deepEqual(installability.installabilityErrors,[]);
    console.log("CHROMIUM_WEB_APP_MANIFEST_INSTALLABILITY_OK");
    await page.locator(".nav-drawer-trigger").tap();
    await page.locator("#nav-drawer").getByRole("link",{name:"下载",exact:true}).waitFor();
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
    await page.screenshot({path:out+"/touch-drawer-390.png",animations:"disabled"});
    await page.locator("#nav-drawer").getByRole("button",{name:"关闭菜单"}).tap();
    await page.locator("#nav-drawer").waitFor({state:"hidden"});
    console.log("CHROMIUM_MOBILE_TOUCH_NAVIGATION_OK");
  } finally {
    if(installContext) await installContext.close();
    await fs.rm(profile,{recursive:true,force:true});
  }
  const browser = await chromium.launch({ executablePath: process.env.CLOUDPIERCER_CHROME, headless: true });
  try {
    const anonymous = await browser.newContext();
    assert.equal((await anonymous.request.get(origin + "/pair/verify")).status(), 401);
    await anonymous.close();
    for (const [width, height] of [[320, 740], [1280, 900], [390, 844]]) {
      const context = await browser.newContext({ viewport: { width, height }, httpCredentials: { username: "owner", password: "browser-fixture" } });
      const page = await context.newPage();
      const cssErrors = [];
      page.on("console", message => { if (message.type() === "error" && /Content Security Policy|stylesheet/.test(message.text())) cssErrors.push(message.text()); });
      await page.goto(origin);
      assert.equal(await page.locator(".hero h1").textContent(), "无形之智，触及万物。");
      assert.equal(await page.locator(".brand img:visible").first().evaluate(el => el.complete && el.naturalWidth === 32), true);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "home overflow");
      await page.screenshot({ path: out + "/home-" + width + ".png", fullPage: true });
      await page.getByRole("link", { name: "下载客户端", exact: true }).first().click();
      await page.getByRole("heading", { name: "下载穿云客户端" }).waitFor();
      assert.match(await page.locator("#install-unix").textContent(), /install\.sh/);
      assert.match(await page.locator("#install-windows").textContent(), /install\.ps1/);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "download overflow");
      await page.screenshot({ path: out + "/download-" + width + ".png", fullPage: true });
      await page.locator('a[href="/download?channel=native#termux"]').first().click();
      const recovery=page.locator("#termux");
      await recovery.waitFor();
      assert.match(await recovery.innerText(),/1 前台连接/);
      assert.match(await recovery.innerText(),/Ctrl\+C/);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "Termux overflow");
      await context.grantPermissions(["clipboard-read","clipboard-write"],{origin});
      await page.locator('[data-copy-target="short-install-unix"]').click();
      await page.waitForFunction(async()=>await navigator.clipboard.readText()==="curl -fsSL https://cp.tomz.io | sh");
      await page.screenshot({path:out+"/termux-"+width+".png",fullPage:true});
      await page.goto(origin+"/api");
      await page.locator('[data-copy-target="cli-foreground"]').click();
      await page.waitForFunction(async()=>await navigator.clipboard.readText()==="cloudpiercer foreground");
      console.log("TERMUX_RECOVERY_COPY_OK", width);
      await page.locator(".nav-drawer-trigger").click();
      await page.locator("#nav-drawer").getByRole("link", { name: "登录", exact: true }).click();
      await page.getByRole("heading", { name: "我的设备" }).waitFor();
      assert.equal(await page.locator("#devices .status.online").count(), 1);
      assert.equal(await page.getByText("未配对", { exact: true }).count(), 1);
      assert.equal(await page.locator(".device").filter({hasText:"未配对"}).getByRole("button",{name:"撤销设备",exact:true}).count(),0);
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "management overflow");
      await page.screenshot({ path: out + "/devices-" + width + ".png", fullPage: true });
      await page.getByRole("link",{name:"设置",exact:true}).click();
      assert.equal(await page.locator(".settings-account strong").textContent(),"owner");
      assert.equal(await page.locator(".settings-account .tag").textContent(),"本地实例");
      await page.getByLabel("显示模式").selectOption("light");
      await page.waitForFunction(()=>document.documentElement.dataset.theme==="light");
      await page.screenshot({path:out+"/local-settings-"+width+".png",fullPage:true,animations:"disabled"});
      await page.getByRole("link",{name:"设备",exact:true}).click();
      await page.getByRole("button", { name: "添加设备",exact:true }).click();
      assert.equal(await page.locator("#add-device").evaluate(el=>el.matches(":popover-open")),true);
      await page.getByLabel("设备短码").fill(code);
      await page.getByRole("button", { name: "核对" }).click();
      await page.getByText(fingerprint, { exact: true }).waitFor();
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true, "review overflow");
      await page.screenshot({ path: out + "/pairing-" + width + ".png", fullPage: true });
      assert.deepEqual(cssErrors, []);
      console.log("LAYOUT_AND_REAL_REVIEW_OK", width);
      if (width === 390) {
        await page.getByRole("button", { name: "确认配对" }).click();
        await page.getByRole("heading", { name: "配对已批准" }).waitFor();
        await page.getByRole("link", { name: "返回设备" }).click();
        await page.getByRole("button", {name:"撤销设备",exact:true}).click();
        await page.getByRole("dialog", { name: "撤销 设备 win？", exact: true }).getByRole("button", { name: "确认撤销", exact: true }).click();
        await page.getByRole("heading", { name: "设备已撤销" }).waitFor();
        await page.getByRole("link", { name: "返回设备" }).click();
        assert.equal(await page.getByText("未配对", { exact: true }).count(), 2);
        console.log("NATIVE_FORM_APPROVAL_AND_REVOCATION_OK");
      }
      await context.close();
    }
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
