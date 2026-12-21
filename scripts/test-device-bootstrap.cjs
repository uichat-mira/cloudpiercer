const test=require('node:test');
const assert=require('node:assert/strict');
const {target,selectRelease,verifyDigest}=require('../internal/webui/assets/install.cjs');
const tag='device-'+'a'.repeat(40);
const platform='darwin-arm64';
const name='cloudpiercer-device-'+platform;
const repo='https://github.com/uichat-mira/cloudpiercer';
const good={tag_name:tag,draft:false,prerelease:true,assets:['.zip','.sha256'].map(s=>({name:name+s,browser_download_url:repo+'/releases/download/'+tag+'/'+name+s}))};
test('supported build matrix',()=>{
  assert.equal(target('darwin','arm64'),'darwin-arm64');
  assert.equal(target('darwin','x64'),'darwin-amd64');
  assert.equal(target('linux','arm64'),'linux-arm64');
  assert.equal(target('android','arm64'),'android-arm64');
  assert.equal(target('linux','x64'),'linux-amd64');
  assert.equal(target('win32','x64'),'windows-amd64');
  assert.throws(()=>target('win32','arm64'));
});
test('only published Phase 1 candidates and canonical assets',()=>{
  const native={...good,tag_name:'device-v0.1.0'};
  assert.equal(selectRelease([native,{...good,draft:true},good],null,platform).tag,tag);
  assert.throws(()=>selectRelease([],null,platform),/No published/);
  assert.throws(()=>selectRelease([native],null,platform),/No published/);
  assert.throws(()=>selectRelease([good],'device-'+'b'.repeat(40),platform),/No published/);
  assert.throws(()=>selectRelease([{...good,assets:good.assets.slice(0,1)}],null,platform),/Incomplete/);
  assert.throws(()=>selectRelease([{...good,assets:good.assets.map(a=>({...a,browser_download_url:'https://evil.invalid'}))}],null,platform),/Incomplete/);
});
test('checksum requires the expected archive and digest',()=>{
  const digest='c'.repeat(64);
  verifyDigest(digest+'  '+name+'.zip\n',name+'.zip',digest);
  assert.throws(()=>verifyDigest(digest+'  other.zip',name+'.zip',digest));
  assert.throws(()=>verifyDigest('0'.repeat(64)+'  '+name+'.zip',name+'.zip',digest));
});
