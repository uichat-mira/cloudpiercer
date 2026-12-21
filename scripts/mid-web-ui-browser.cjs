const assert = require("node:assert/strict");
const { chromium } = require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const [origin, issuer, code, out] = process.argv.slice(2);
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CLOUDPIERCER_CHROME, headless:true});
  try {
    for (const [width,height,scheme,account] of [[390,844,"light","browser-owner"],[1280,900,"dark","browser-owner"],[430,932,"dark","browser-owner"],[320,740,"light","browser-empty"]]) {
      const context=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width,height},colorScheme:scheme});
      const page=await context.newPage();
      const drawer=page.locator("#nav-drawer");
      const trigger=page.locator(".nav-drawer-trigger");
      const openDrawer=async()=>{await trigger.click(); await drawer.waitFor(); assert.equal(await drawer.evaluate(el=>el.matches(":popover-open")),true);};
      const closeDrawer=async()=>{await page.keyboard.press("Escape"); await drawer.waitFor({state:"hidden"}); assert.equal(await trigger.evaluate(el=>document.activeElement===el),true);};
      const login=async()=>{await openDrawer(); await drawer.getByRole("link",{name:"登录",exact:true}).click();};
      const devices=async()=>{await openDrawer(); await drawer.getByRole("link",{name:"我的设备",exact:true}).click();};
      const logout=async()=>{await openDrawer(); await drawer.getByRole("button",{name:"退出",exact:true}).click(); await openDrawer(); await drawer.getByRole("link",{name:"登录",exact:true}).waitFor(); await closeDrawer();};
      const checkLayout=async()=>{
        assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,"horizontal overflow");
        assert.equal(await page.locator(".brand img:visible").first().evaluate(el=>el.complete && el.naturalWidth===32),true);
      };
      for(const [route,heading] of [["/download","下载穿云客户端"],["/connect","连接方法"],["/self-host","私有化部署"]]) {
        await page.goto(origin+route);
        await page.getByRole("heading",{name:heading,exact:true}).waitFor();
        await checkLayout();
        await openDrawer();
        assert.equal(await drawer.getByRole("link",{name:"登录",exact:true}).getAttribute("href"),"/pair/verify");
        for(const label of ["下载","连接方法","私有化部署","实例管理员入口"]) await drawer.getByRole("link",{name:label,exact:true}).waitFor();
        if(width<960) {
          assert.equal(await page.locator(".pubnav__links").isVisible(),false);
          assert.equal(await page.locator(".pubnav").evaluate(el=>Math.round(el.getBoundingClientRect().height)),60);
          assert.equal(await page.locator(".pubnav .theme-toggle").isVisible(),true);
        }
        assert.equal(await page.locator(".pubfoot").textContent(),"Developed by Tomz · Mira Organization");
        if(route==="/download") await page.screenshot({path:out+"/public-drawer-"+width+".png"});
        if(route==="/download") {
          await page.mouse.click(8,Math.floor(height/2));
          await drawer.waitFor({state:"hidden"});
          await openDrawer();
          await drawer.getByRole("button",{name:"关闭菜单"}).click();
          await drawer.waitFor({state:"hidden"});
          await openDrawer();
        }
        await closeDrawer();
        const assetURLs=await page.locator('link[rel="stylesheet"],link[rel="icon"],link[rel="apple-touch-icon"],script[src]').evaluateAll(els=>els.map(el=>el.href||el.src));
        for(const url of assetURLs) assert.equal((await context.request.get(url)).status(),200,url);
        await page.screenshot({path:out+"/hosted-"+route.slice(1)+"-"+width+".png",fullPage:true});
      }
      await page.goto(origin);
      await checkLayout();
      await page.screenshot({path:out+"/hosted-home-"+width+".png",fullPage:true});
      await login();
      await page.getByRole("link",{name:account,exact:true}).click();
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      assert.equal(new URL(page.url()).pathname,"/pair/verify");
      await checkLayout();
      assert.equal(await page.locator(".topbar .account-name").textContent(),"display-"+account);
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
        await devices();
        await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      }
      assert.equal(await drawer.evaluate(el=>el.matches(":popover-open")),false);
      await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
      if(account==="browser-owner"){
        const row=page.locator(".device").filter({hasText:"fixture-online"});
        const revoke=row.getByRole("button",{name:"撤销设备",exact:true});
        assert.equal((await revoke.textContent()).trim(),"");
        const state=await row.locator(".status").boundingBox(), action=await revoke.boundingBox();
        assert.ok(state&&action&&Math.abs(state.y+state.height/2-action.y-action.height/2)<2);
        await revoke.click();
        await page.getByRole("dialog",{name:"撤销 fixture-online？",exact:true}).waitFor();
        await page.getByRole("button",{name:"取消",exact:true}).click();
        await page.getByRole("dialog",{name:"撤销 fixture-online？",exact:true}).waitFor({state:"hidden"});
        assert.equal(await row.locator(".status.online").count(),1);
      }
      await page.screenshot({path:out+"/hosted-devices-"+width+".png",fullPage:true,animations:"disabled"});
      for (const route of ["/download","/connect","/self-host","/?utm_source=browser"]) {
        await page.goto(origin+route); await checkLayout();
        await openDrawer();
        assert.equal(await drawer.getByRole("link",{name:"登录",exact:true}).count(),0);
        await drawer.getByRole("button",{name:"退出",exact:true}).waitFor();
        assert.equal(await drawer.locator(".drawer-account strong").textContent(),"display-"+account);
        await closeDrawer();
      }
      await devices();
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      assert.equal(await page.locator("#connection,#authorizations,#download").count(),0);
      await page.getByRole("link",{name:"MCP 接入",exact:true}).click();
      assert.equal(new URL(page.url()).pathname,"/pair/connection");
      await page.getByRole("heading",{name:"MCP 接入",exact:true}).waitFor();
      assert.equal(await page.locator("#devices").count(),0);
      await checkLayout();
      await page.screenshot({path:out+"/hosted-connection-"+width+".png",fullPage:true});
      await context.grantPermissions(["clipboard-read","clipboard-write"],{origin});
      assert.equal(await page.getByRole("tab").count(),0);
      const endpoint = page.locator("#mcp-endpoint");
      const copyButton = page.getByRole("button",{name:"复制地址",exact:true});
      assert.equal((await copyButton.textContent()).trim(),"");
      const eRect=await endpoint.boundingBox(), cRect=await copyButton.boundingBox();
      assert.ok(eRect&&cRect&&cRect.x>=eRect.x+eRect.width-1&&Math.abs((eRect.y+eRect.height/2)-(cRect.y+cRect.height/2))<2,"copy remains to the right");
      assert.equal(await page.locator("#connection .action-row .row-chevron").count(),3);
      assert.equal(await page.locator("#connection .action-row .meta").count(),0);
      assert.equal(await page.getByRole("link",{name:"Mira 客户端",exact:true}).getAttribute("href"),issuer+"/account/services");
      await copyButton.click();
      assert.equal(await page.evaluate(()=>navigator.clipboard.readText()),origin+"/mcp");
      await page.getByRole("button",{name:"OAuth",exact:true}).click();
      assert.equal(await page.locator("#oauth-details").evaluate(el=>el.matches(":popover-open")),true);
      await checkLayout();
      await page.getByRole("dialog",{name:"OAuth 配置"}).waitFor();
      await page.screenshot({path:out+"/hosted-oauth-config-"+width+".png",animations:"disabled"});
      const popup=await page.locator("#oauth-details .dlg-panel").boundingBox();
      assert.ok(popup&&popup.x>=0&&popup.y>=0&&popup.x+popup.width<=width+1&&popup.y+popup.height<=height+1,"dialog inside viewport");
      await page.getByRole("button",{name:"复制 MCP 配置",exact:true}).click();
      await page.getByRole("status").filter({hasText:"已复制"}).waitFor();
      const oauthConfig=JSON.parse(await page.evaluate(()=>navigator.clipboard.readText()));
      assert.equal(oauthConfig.mcpServers.cloudpiercer.url,origin+"/mcp");
      await page.keyboard.press("Escape");
      assert.equal(await page.locator("#oauth-details").evaluate(el=>el.matches(":popover-open")),false);
      const rect=async(sel)=>page.locator(sel).evaluate(el=>{const r=el.getBoundingClientRect();return [Math.round(r.left),Math.round(r.width)]});
      const connectionRect=await rect("#connection");
      await page.getByRole("link",{name:"静态令牌",exact:true}).click();
      assert.equal(new URL(page.url()).pathname,"/pair/authorizations");
      await page.getByRole("heading",{name:"授权",exact:true}).waitFor();
      await page.getByRole("link",{name:"设置",exact:true}).first().click();
      await checkLayout();
      assert.deepEqual(await rect(".settings"),connectionRect);
      assert.equal(await page.locator(".settings").getByRole("link",{name:"管理 Mira ID"}).count(),0);
      await openDrawer();
      assert.equal(await drawer.getByRole("link",{name:"管理 Mira ID"}).getAttribute("href"),issuer+"/account");
      assert.equal(await drawer.getByRole("link",{name:"实例管理员入口"}).count(),1);
      assert.equal(await page.locator(".topbar__title,.owner-link").count(),0);
      await page.screenshot({path:out+"/account-drawer-"+width+".png"});
      await closeDrawer();
      assert.equal(await page.locator(".settings").getByText("display-"+account,{exact:true}).count(),1);
      const settings=page.locator(".settings");
      assert.equal(await settings.locator(".settings-account .tag").textContent(),"Mira ID");
      for(const obsolete of ["服务地址","登录方式","会话","管理 Mira ID","下载客户端"]) assert.equal(await settings.getByText(obsolete,{exact:true}).count(),0);
      const themeSelect=page.getByLabel("显示模式",{exact:true});
      const effective=()=>page.evaluate(()=>document.documentElement.dataset.theme);
      const labelBox=await settings.locator('label[for=theme-choice]').boundingBox(), selectBox=await themeSelect.boundingBox();
      assert.ok(labelBox&&selectBox&&selectBox.x>labelBox.x+labelBox.width&&Math.abs(labelBox.y+labelBox.height/2-selectBox.y-selectBox.height/2)<2);
      assert.equal(await themeSelect.inputValue(),"system");
      assert.equal(await effective(),scheme);
      await themeSelect.selectOption("dark"); assert.equal(await effective(),"dark");
      await page.reload(); assert.equal(await themeSelect.inputValue(),"dark"); assert.equal(await effective(),"dark");
      await page.getByRole("link",{name:"设备",exact:true}).click(); assert.equal(await effective(),"dark");
      await page.getByRole("link",{name:"设置",exact:true}).click();
      await themeSelect.selectOption("light"); assert.equal(await effective(),"light");
      await page.locator(".topbar [data-theme-toggle]").click();
      assert.equal(await themeSelect.inputValue(),"dark"); assert.equal(await effective(),"dark");
      await themeSelect.selectOption("system");
      await page.emulateMedia({colorScheme:"light"}); await page.waitForFunction(()=>document.documentElement.dataset.theme==="light");
      await page.emulateMedia({colorScheme:"dark"}); await page.waitForFunction(()=>document.documentElement.dataset.theme==="dark");
      await page.emulateMedia({colorScheme:scheme}); await page.waitForFunction(s=>document.documentElement.dataset.theme===s,scheme);
      await page.reload(); assert.equal(await themeSelect.inputValue(),"system"); assert.equal(await effective(),scheme);
      assert.equal(await settings.locator(".about-product img").evaluate(el=>el.complete&&el.naturalWidth===512),true);
      await settings.getByText("穿云 Cloudpiercer",{exact:true}).waitFor();
      await settings.getByText("无形之智，触及万物。",{exact:true}).waitFor();
      assert.equal(await settings.getByRole("link",{name:"开源项目",exact:true}).getAttribute("href"),"https://github.com/uichat-mira/cloudpiercer");
      assert.equal(await settings.getByRole("link",{name:"MIT 许可证",exact:true}).getAttribute("href"),"https://github.com/uichat-mira/cloudpiercer/blob/dev/LICENSE");
      assert.ok((await settings.locator(".about-version").innerText()).includes("Server 构建"));
      await checkLayout();
      await page.screenshot({path:out+"/hosted-settings-"+width+".png",fullPage:true,animations:"disabled"});
      await page.getByRole("link",{name:"授权",exact:true}).click();
      await checkLayout();
      assert.deepEqual(await rect("#authorizations"),connectionRect);
      if(account==="browser-owner"){
        // Prove the real browser management path is local after login.
        assert.equal((await context.request.post(issuer+"/fixture/down")).status(),204);
        // Account scope includes both online and offline devices.
        await page.getByRole("button",{name:"创建令牌",exact:true}).click();
        await page.getByLabel("名称",{exact:true}).fill("Browser fixture PAT");
        await page.getByLabel("有效期",{exact:true}).selectOption("30");
        assert.equal(await page.locator('#create-pat input[name=device]').count(),0);
        assert.equal(await page.locator('#create-pat input[name=scope]').inputValue(),"account");
        await page.screenshot({path:out+"/hosted-pat-create-"+width+".png"});
        await page.getByRole("button",{name:"签发令牌",exact:true}).click();
        await page.getByRole("heading",{name:"个人访问令牌已签发",exact:true}).waitFor();
        await checkLayout();
        await page.screenshot({path:out+"/hosted-pat-result-"+width+".png",fullPage:true,mask:[page.locator("#pat-config")]});
        const config=JSON.parse(await page.locator("#pat-config").inputValue());
        const auth=config.mcpServers.cloudpiercer.headers.Authorization;
        assert.equal(auth.startsWith("Bearer cp_pat_"),true);
        await page.getByRole("button",{name:"复制 MCP 配置",exact:true}).click();
        await page.getByRole("status").filter({hasText:"已复制"}).waitFor();
        assert.equal((await page.evaluate(()=>navigator.clipboard.readText()))===await page.locator("#pat-config").inputValue(),true);
        // Remove the synthetic token from the shared OS clipboard.
        await page.evaluate(()=>navigator.clipboard.writeText(""));
        await page.getByRole("link",{name:"返回授权管理",exact:true}).click();
        const ledger=await context.request.get(origin+"/pair/authorization/list");
        assert.equal(ledger.status(),200);
        const entries=await ledger.json();
        assert.equal(entries.length,1);
        assert.equal(entries[0].Kind,"pat");
        assert.deepEqual(entries[0].Devices,["fixture-offline","fixture-online"]);
        assert.equal(JSON.stringify(entries).includes(auth),false);
        assert.equal((await page.content()).includes(auth),false);
        await checkLayout();
        await page.screenshot({path:out+"/hosted-authorizations-"+width+".png",fullPage:true});
        const grantRow=page.locator("[data-auth-kind=pat]");
        assert.equal(await grantRow.count(),1);
        assert.equal(await grantRow.getByText("fixture-online",{exact:true}).count(),0);
        assert.equal(await grantRow.locator(".row-chevron").count(),1);
        await page.getByRole("button",{name:"OAuth",exact:true}).click();
        assert.equal(await grantRow.isVisible(),false);
        await page.getByText("没有此类型的授权。",{exact:true}).waitFor();
        await page.getByRole("button",{name:"个人令牌",exact:true}).click();
        await grantRow.waitFor();
        await grantRow.click();
        const detail=page.getByRole("dialog",{name:"Browser fixture PAT",exact:true});
        await detail.waitFor();
        assert.equal(await detail.locator("dd").filter({hasText:"fixture-online"}).count(),1);
        for(const field of ["授权设备","有效期","最近使用"]) await detail.getByText(field,{exact:true}).waitFor();
        await page.screenshot({path:out+"/hosted-grant-detail-"+width+".png",animations:"disabled"});
        await page.keyboard.press("Escape");
        await detail.waitFor({state:"hidden"});
        await grantRow.click();
        await page.getByRole("button",{name:"更换令牌（旧令牌失效）",exact:true}).click();
        await page.getByRole("heading",{name:"个人访问令牌已签发",exact:true}).waitFor();
        const rotated=JSON.parse(await page.locator("#pat-config").inputValue()).mcpServers.cloudpiercer.headers.Authorization;
        assert.equal(rotated.startsWith("Bearer cp_pat_") && rotated!==auth,true);
        await page.getByRole("link",{name:"返回授权管理",exact:true}).click();
        const replacement=await (await context.request.get(origin+"/pair/authorization/list")).json();
        assert.equal(replacement.length,1);
        assert.notEqual(replacement[0].ID,entries[0].ID);
        assert.deepEqual(replacement[0].Devices,["fixture-offline","fixture-online"]);
        assert.equal((await context.request.post(origin+"/pair/pat/create",{headers:{Origin:origin},form:{name:"foreign fixture",days:"30",device:"not-owned"}})).status(),400);
        await page.locator("[data-auth-kind=pat]").click();
        await page.getByRole("button",{name:"确认撤销授权",exact:true}).click();
        await page.getByText("暂无有效的第三方授权。",{exact:true}).waitFor();
        assert.equal((await (await context.request.get(origin+"/pair/authorization/list")).json()).length,0);
        assert.equal((await context.request.post(issuer+"/fixture/up")).status(),204);
      } else {
        assert.equal(await page.getByRole("button",{name:"创建令牌",exact:true}).count(),0);
        assert.equal((await (await context.request.get(origin+"/pair/authorization/list")).json()).length,0);
        await page.screenshot({path:out+"/hosted-authorizations-"+width+".png",fullPage:true});
      }
      await page.getByRole("link",{name:"设备",exact:true}).click();
      assert.deepEqual(await rect("#devices"),connectionRect);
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
      await openDrawer();
      await drawer.getByRole("link",{name:"实例管理员入口",exact:true}).click();
      await page.getByRole("heading",{name:"初始化实例"}).waitFor();
      await login();
      await page.getByRole("heading",{name:"我的设备",exact:true}).waitFor();
      if(account==="browser-empty"){
        assert.equal((await context.request.post(issuer+"/fixture/revoke-empty")).status(),204);
        // Upstream revocation is not a local browser logout; a new login
        // will still require valid upstream authentication.
        assert.equal((await context.request.get(origin+"/pair/verify")).status(),200);
        await page.getByRole("link",{name:"设置",exact:true}).first().click();
        await logout();
        const rejected=await context.request.post(origin+"/pair/approve",{headers:{Origin:origin},form:{code}});
        assert.equal(rejected.status(),403);
      } else {
        await page.goto(origin+"/self-host");
        await logout();
      }
      console.log("HOSTED_BROWSER_LOGIN_RETURN_ISOLATION_PAIRING_OWNER_LOGOUT_OK",width,scheme,account);
      await context.close();
    }
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});
