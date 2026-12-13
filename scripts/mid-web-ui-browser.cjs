const assert = require("node:assert/strict");
const { chromium } = require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const [origin, issuer, code, out] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CLOUDPIERCER_CHROME, headless:true});
  try {
    for (const [width,height,scheme,account] of [[390,844,"light","browser-owner"],[1280,900,"dark","browser-owner"],[320,740,"light","browser-empty"]]) {
      const context=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width,height},colorScheme:scheme});
      const page=await context.newPage();
      const checkLayout=async()=>{
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,"horizontal overflow");
        assert.equal(await page.locator(".brand img").evaluate(el=>el.complete && el.naturalWidth===512),true);
      };
      await page.goto(origin);
      await checkLayout();
      await page.screenshot({path:out+"/hosted-home-"+width+".png",fullPage:true});
      await page.getByRole("link",{name:"使用 Mira ID 登录",exact:true}).click();
      await page.getByRole("link",{name:account,exact:true}).click();
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      assert.equal(new URL(page.url()).pathname,"/pair/verify");
      await checkLayout();
      assert.equal(await page.locator(".account-line").textContent(),"Mira ID："+account);
      if(account==="browser-owner"){
        assert.equal(await page.locator("#devices .status.online").count(),1);
        assert.equal(await page.getByText("离线",{exact:true}).count(),1);
        assert.equal(await page.getByText("fixture-online",{exact:true}).count(),1);
      } else {
        await page.getByRole("heading",{name:"还没有设备"}).waitFor();
        assert.equal(await page.getByText("fixture-online",{exact:true}).count(),0);
        await page.getByRole("link",{name:"安装客户端",exact:true}).last().click();
        await page.getByRole("heading",{name:"下载穿云客户端"}).waitFor();
        assert.equal(new URL(page.url()).pathname,"/download");
        await page.getByRole("link",{name:"首页",exact:true}).click();
        await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      }
      await page.screenshot({path:out+"/hosted-devices-"+width+".png",fullPage:true});
      await page.goto(origin+"/?utm_source=browser");
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      assert.equal(await page.locator("#connection,#authorizations,#download").count(),0);
      await page.getByRole("link",{name:"MCP 接入",exact:true}).click();
      assert.equal(new URL(page.url()).pathname,"/pair/connection");
      await page.getByRole("heading",{name:"MCP 接入",exact:true}).waitFor();
      assert.equal(await page.locator("#devices").count(),0);
      await page.getByRole("link",{name:"设备",exact:true}).click();
      await page.getByRole("button",{name:"添加设备",exact:true}).click();
      assert.equal(await page.locator("#add-device").evaluate(el=>el.matches(":popover-open")),true);
      await page.screenshot({path:out+"/hosted-add-"+width+".png"});
      await page.keyboard.press("Escape");
      assert.equal(await page.locator("#add-device").evaluate(el=>el.matches(":popover-open")),false);
      await page.getByRole("button",{name:"添加设备",exact:true}).click();
      await page.getByLabel("设备短码").fill("INVALID");
      await page.getByRole("button",{name:"核对",exact:true}).click();
      await page.getByRole("alert").waitFor();
      await page.getByLabel("设备短码").fill(code);
      await page.getByRole("button",{name:"核对",exact:true}).click();
      await page.getByRole("heading",{name:"确认设备 · fixture-new"}).waitFor();
      await checkLayout();
      await page.screenshot({path:out+"/hosted-pairing-"+width+".png",fullPage:true});
      await page.getByRole("link",{name:"实例管理员入口",exact:true}).click();
      await page.getByRole("heading",{name:"初始化实例"}).waitFor();
      await page.getByRole("link",{name:"我的设备",exact:true}).click();
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      if(account==="browser-empty"){
        assert.equal((await context.request.post(issuer+"/fixture/revoke-empty")).status(),204);
        const rejected=await context.request.post(origin+"/pair/approve",{headers:{Origin:origin},form:{code}});
        assert.equal(rejected.status(),403);
        assert.match(await rejected.text(),/登录已失效/);
        await page.getByRole("button",{name:"退出",exact:true}).click();
        await page.getByRole("link",{name:"使用 Mira ID 登录",exact:true}).waitFor();
      } else {
        await page.getByRole("button",{name:"退出",exact:true}).click();
        await page.getByRole("link",{name:"使用 Mira ID 登录",exact:true}).waitFor();
      }
      console.log("HOSTED_BROWSER_LOGIN_RETURN_ISOLATION_PAIRING_OWNER_LOGOUT_OK",width,scheme,account);
      await context.close();
    }
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
