const assert = require("node:assert/strict");
const fs = require("node:fs");
const { chromium } = require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const [origin, out] = process.argv.slice(2);
const bootstrap = fs.readFileSync(0, "utf8").trim();
const fixture = "fixture-owner-browser-password";
(async () => {
  const browser = await chromium.launch({executablePath: process.env.CLOUDPIERCER_CHROME, headless: true});
  try {
    const context = await browser.newContext({ignoreHTTPSErrors:true, viewport:{width:390,height:844}});
    const page = await context.newPage();
    const errors = [];
    page.on("console", m => { if (m.type()==="error" && /Content Security Policy|stylesheet/.test(m.text())) errors.push(m.text()); });
    const layout = async () => {
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true);
      assert.equal(await page.locator(".brand img:visible").first().evaluate(el => el.complete && el.naturalWidth===32),true);
      assert.deepEqual(errors,[]);
    };
    await page.goto(origin+"/owner?utm_source=chatgpt.com");
    await page.getByRole("heading",{name:"初始化实例"}).waitFor();
    await layout();
    await page.screenshot({path:out+"/owner-setup-390.png",fullPage:true});
    await page.locator('input[name=bootstrap]').fill(bootstrap);
    await page.locator('input[name=password]').fill(fixture);
    await page.locator('input[name=confirm]').fill(fixture);
    await page.getByRole("button",{name:"初始化",exact:true}).click();
    await page.getByRole("heading",{name:"应用管理"}).waitFor();
    await layout();
    await page.screenshot({path:out+"/owner-app-390.png",fullPage:true});
    await page.setViewportSize({width:1280,height:900});
    await layout();
    await page.screenshot({path:out+"/owner-app-1280.png",fullPage:true});
    assert.equal(await page.locator(".account-name").textContent(),"admin");
    await page.locator(".nav-drawer-trigger").click();
    await page.getByRole("dialog",{name:"账户"}).waitFor();
    assert.equal(await page.locator("#nav-drawer").getByText("实例管理员",{exact:true}).count(),1);
    await page.locator("#nav-drawer").getByRole("button",{name:"退出",exact:true}).click();
    await page.getByRole("heading",{name:"实例管理员"}).waitFor();
    await page.setViewportSize({width:320,height:740});
    await layout();
    await page.screenshot({path:out+"/owner-login-320.png",fullPage:true});
    await page.locator('input[name=password]').fill(fixture);
    await page.getByRole("button",{name:"登录",exact:true}).click();
    await page.getByRole("heading",{name:"应用管理"}).waitFor();
    await layout();
    console.log("OWNER_NATIVE_SETUP_LOGIN_LOGOUT_AND_LAYOUT_OK 320/390/1280");
    await context.close();
  } finally {await browser.close();}
})().catch(e=>{console.error(e.message);process.exitCode=1;});
