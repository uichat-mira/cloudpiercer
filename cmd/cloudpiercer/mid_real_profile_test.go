package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uichat-mira/cloudpiercer/internal/gateway"
	"github.com/uichat-mira/cloudpiercer/internal/mid"
	"github.com/uichat-mira/cloudpiercer/internal/transport"
	"golang.org/x/time/rate"
)

// Opt-in cross-repository verification against an actual cloud-auth checkout.
// The disposable DB and both HTTPS listeners are isolated; no production
// account or app credentials are used. MID routes, PKCE, DB and the account
// profile response are the real implementation, not mocked HTTP responses.
func TestRealMIDAccountProfile(t *testing.T) {
	api := os.Getenv("CLOUDPIERCER_REAL_MID_API")
	node := os.Getenv("CLOUDPIERCER_REAL_MID_NODE")
	if api == "" || node == "" || os.Getenv("CLOUDPIERCER_PLAYWRIGHT_MODULE") == "" || os.Getenv("CLOUDPIERCER_CHROME") == "" {
		t.Skip("requires isolated cloud-auth API checkout with dependencies and Node 24; see docs/web-ui.md")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir := t.TempDir()
	var proxy atomic.Pointer[httputil.ReverseProxy]
	issuer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := proxy.Load(); p != nil {
			p.ServeHTTP(w, r)
			return
		}
		http.Error(w, "fixture not ready", 503)
	}))
	defer issuer.Close()
	authOrigin := strings.Replace(issuer.URL, "127.0.0.1", "localhost", 1)
	mux := http.NewServeMux()
	public := httptest.NewUnstartedServer(http.NewCrossOriginProtection().Handler(mux))
	defer public.Close()
	origin := "https://" + public.Listener.Addr().String()
	const appID = "app-rel032-real-mid"
	secret := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	rt := issuer.Client().Transport.(*http.Transport).Clone()
	rt.TLSClientConfig.ServerName = "example.com"
	app, err := mid.NewApplication(appID, origin, authOrigin, secret, 1, func(string) bool { return true }, rt)
	if err != nil {
		t.Fatal(err)
	}
	v, err := mid.NewVerifier(appID, origin+"/mcp", []byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig","alg":"EdDSA","kid":"fixture","x":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := gateway.NewOwnedMIDRegistry(v)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "bindings.json")
	if err = os.WriteFile(state, []byte(`{"devices":[],"retired":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	bindings, err := newLiveBindings(state, reg.Registry())
	if err != nil {
		t.Fatal(err)
	}
	p := &pairHTTP{origin: origin, owned: true, bindings: bindings, app: app, sessions: map[string]pairSession{}, adminRate: rate.NewLimiter(100, 100), deviceRate: rate.NewLimiter(100, 100), disconnect: func(transport.Principal) {}}
	app.EnableManagementUI(p.managementAccount)
	app.Register(mux)
	p.register(mux)
	public.StartTLS()
	ca := filepath.Join(dir, "test-ca.pem")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: public.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(dir, "mid-url")
	// Actual MID services from its tested source. Registration transport uses
	// loopback HTTPS to the real Cloudpiercer manifest and proof handler.
	const bootstrap = `
import { createTestOAuthContext } from "./tests/helpers/oauth.ts";
import { ApplicationInstanceService } from "./src/application-instances/service.ts";
import { writeFileSync } from "node:fs";
const [db,ready,origin,appId,appSecret]=process.argv.slice(1);
const c=createTestOAuthContext(db);
const password="local fixture password only";
await c.service.provisionAccount("rel032-alice",password);
await c.service.provisionAccount("rel032-bob",password);
const owner=c.db.prepare("SELECT id FROM accounts WHERE username=?").get("rel032-alice").id;
const request=async (url,options)=>{const r=await fetch(url,options);return {status:r.status,body:await r.json()}};
await new ApplicationInstanceService(c.db,{
 get:url=>request(url),
 post:(url,body)=>request(url,{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify(body)})
}).register(owner,{origin,appId,appSecret});
const address=await c.app.listen({host:"127.0.0.1",port:0});
writeFileSync(ready,address,{mode:0o600});
`
	var log bytes.Buffer
	cmd := exec.CommandContext(ctx, node, "--import", "tsx", "--input-type=module", "-e", bootstrap, filepath.Join(dir, "mid.sqlite"), ready, origin, appID, secret)
	cmd.Dir = api
	cmd.Env = append(os.Environ(), "NODE_ENV=test", "NODE_EXTRA_CA_CERTS="+ca)
	cmd.Stdout = &log
	cmd.Stderr = &log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}()
	var address []byte
	for i := 0; i < 100; i++ {
		address, err = os.ReadFile(ready)
		if err == nil && len(address) > 0 {
			break
		}
		select {
		case e := <-done:
			t.Fatalf("actual MID start: %v\n%s", e, log.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if len(address) == 0 {
		t.Fatal("actual MID failed to become ready")
	}
	target, err := url.Parse(string(address))
	if err != nil {
		t.Fatal(err)
	}
	proxy.Store(httputil.NewSingleHostReverseProxy(target))
	const browser = `
const assert=require("node:assert/strict");
const {chromium}=require(process.env.CLOUDPIERCER_PLAYWRIGHT_MODULE);
const origin=process.argv[1],issuer=process.argv[2];
(async()=>{const browser=await chromium.launch({executablePath:process.env.CLOUDPIERCER_CHROME,headless:true});
try{
for(const [username,width] of [["rel032-alice",1280],["rel032-bob",390]]){
 const c=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width,height:844}});
 const page=await c.newPage();await page.goto(origin);
 await page.locator(".nav-drawer-trigger").click();
 await page.locator("#nav-drawer").getByRole("link",{name:"登录",exact:true}).click();
 await page.locator('input[name="username"]').fill(username);
 await page.locator('input[name="password"]').fill("local fixture password only");
 await page.locator('button[type="submit"]').click();
 await page.waitForURL(origin+"/pair/verify",{timeout:15000});
 assert.equal(await page.locator(".topbar .account-name").textContent(),username);
 for(const path of ["/","/download","/connect","/self-host"]){
  await page.goto(origin+path);
  await page.locator(".nav-drawer-trigger").click();
  assert.equal(await page.locator("#nav-drawer .drawer-account strong").textContent(),username);
  await page.keyboard.press("Escape");
 }
 await page.goto(origin+"/pair/settings");
 assert.equal(await page.locator(".settings").getByText(username,{exact:true}).count(),1);
 await page.locator(".nav-drawer-trigger").click();
 assert.equal(await page.getByRole("link",{name:"管理 Mira ID"}).getAttribute("href"),issuer+"/account");
 await page.getByRole("button",{name:"退出",exact:true}).click();
 await page.locator(".nav-drawer-trigger").click();
 await page.locator("#nav-drawer").getByRole("link",{name:"登录",exact:true}).waitFor();
 assert.equal(await page.locator(".account-name").count(),0);
 console.log("ACTUAL_MID_PKCE_PROFILE_LOGIN_LOGOUT_OK",username,width);
 await c.close();
}
}finally{await browser.close()}})().catch(e=>{console.error(e);process.exit(1)});
`
	b := exec.CommandContext(ctx, node, "-e", browser, origin, authOrigin)
	output, e := b.CombinedOutput()
	t.Logf("%s", output)
	if e != nil {
		t.Fatal(e)
	}
}
