const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { chromium } = require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const origin = process.argv[2];
(async () => {
  const browser = await chromium.launch({executablePath:process.env.CLOUDPIERCER_CHROME,headless:true});
  try {
    const context=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width:390,height:844}});
    const registration=await context.request.post(origin+"/register",{data:{client_name:"Browser fixture",redirect_uris:[origin+"/client-callback"],token_endpoint_auth_method:"none",grant_types:["authorization_code"]}});
    assert.equal(registration.status(),201);
    const {client_id}=await registration.json();
    const query=new URLSearchParams({client_id,redirect_uri:origin+"/client-callback",response_type:"code",state:"fixture-state",code_challenge_method:"S256",code_challenge:createHash("sha256").update("v".repeat(43)).digest("base64url"),resource:origin+"/mcp",scope:"cloudpiercer.access"});
    const page=await context.newPage();
    await page.goto(origin+"/authorize?"+query);
    await page.getByRole("button",{name:"批准",exact:true}).waitFor();
    assert.equal(new URL(page.url()).pathname,"/oauth/consent");
    assert.equal(new URL(page.url()).searchParams.has("code"),false);
    assert.equal(await page.locator(".brand img").evaluate(el=>el.complete && el.naturalWidth===512),true);
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
    const cookies=await context.cookies(origin);
    assert.equal(cookies.some(c=>c.name==="__Host-cloudpiercer-consent-"+new URL(page.url()).searchParams.get("flow") && c.secure && c.httpOnly),true);
    const consentURL=page.url();
    const wrongFlow=new URL(consentURL);
    wrongFlow.searchParams.set("flow","a".repeat(43));
    assert.equal((await context.request.get(wrongFlow.href)).status(),403);
    const anonymous=await browser.newContext({ignoreHTTPSErrors:true});
    assert.equal((await anonymous.request.get(consentURL)).status(),403);
    await anonymous.close();
    let fields=await page.locator('form').first().locator('input[type=hidden]').evaluateAll(els=>Object.fromEntries(els.map(e=>[e.name,e.value])));
    assert.equal(fields.decision,"allow");
    assert.equal((await context.request.post(origin+"/oauth/consent",{form:{...fields,decision:"wrong"}})).status(),403);
    const second=await context.newPage();
    await second.goto(origin+"/authorize?"+query);
    await second.getByRole("button",{name:"批准",exact:true}).waitFor();
    assert.notEqual(new URL(second.url()).searchParams.get("flow"),fields.flow);
    await second.getByRole("button",{name:"批准",exact:true}).click();
    assert.equal(await second.locator("body").innerText(),"FIXTURE_CALLBACK_OK");
    await second.close();
    await page.reload();
    await page.getByRole("button",{name:"批准",exact:true}).waitFor();
    const stale=fields;
    fields=await page.locator('form').first().locator('input[type=hidden]').evaluateAll(els=>Object.fromEntries(els.map(e=>[e.name,e.value])));
    assert.notEqual(fields.proof,stale.proof);
    const submit=(form,headers={Origin:origin})=>context.request.post(origin+"/oauth/consent",{form,headers,maxRedirects:0});
    assert.equal((await submit(stale)).status(),403);
    assert.equal((await submit({...fields,proof:"a".repeat(43)})).status(),403);
    assert.equal((await submit(fields,{Origin:"https://foreign.example"})).status(),403);
    assert.equal((await submit(fields,{})).status(),403);
    // Reproduce the observed production failure: consent GET succeeded but
    // the corresponding cookie is not present on the subsequent POST.
    await context.clearCookies({name:"__Host-cloudpiercer-consent-"+fields.flow});
    assert.equal((await context.cookies(origin)).some(c=>c.name==="__Host-cloudpiercer-consent-"+fields.flow),false);
    page.on("request",r=>{if(r.url()===origin+"/oauth/consent"){const d=new URLSearchParams(r.postData());console.log("form fields:",[...d.keys()].join(","),"decision:",d.get("decision"));}});
    await page.getByRole("button",{name:"批准",exact:true}).click();
    assert.equal(await page.locator("body").innerText(),"FIXTURE_CALLBACK_OK","native browser submit");
    assert.equal((await submit(fields)).status(),403);
    console.log("NATIVE_OAUTH_CONSENT_OK; parallel consent isolation, cookie loss on POST recovered, anonymous GET, stale proof, wrong origin and replay denied");
  } finally {await browser.close();}
})().catch(e=>{console.error(e);process.exitCode=1;});

