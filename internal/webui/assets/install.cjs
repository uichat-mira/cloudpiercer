// Shared first-install bootstrap. GitHub Releases is the only release authority.
// Phase 1 tags are device-<full SHA>; never silently pick a native-Go release.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const crypto = require('node:crypto');
const {spawnSync} = require('node:child_process');
const {Readable} = require('node:stream');
const {pipeline} = require('node:stream/promises');

const repo = 'https://github.com/uichat-mira/cloudpiercer';
const supported = new Set(['darwin-arm64','darwin-amd64','linux-amd64','linux-arm64','android-arm64','windows-amd64']);
function target(platform, arch) {
  const name = (platform === 'win32' ? 'windows' : platform) + '-' + (arch === 'x64' ? 'amd64' : arch);
  if (!supported.has(name)) throw new Error('Unsupported platform: '+name);
  return name;
}
function selectRelease(releases, tag, platform) {
  const r = releases.find(r => !r.draft && r.prerelease && /^device-[0-9a-f]{40}$/.test(r.tag_name) && (!tag || r.tag_name === tag));
  if (!r) throw new Error('No published Phase 1 DC candidate. See '+repo+'/releases');
  const name = 'cloudpiercer-device-'+platform;
  for (const suffix of ['.zip','.sha256']) {
    const file = name+suffix;
    const url = repo+'/releases/download/'+r.tag_name+'/'+file;
    if (!r.assets.some(a => a.name === file && a.browser_download_url === url)) throw new Error('Incomplete candidate: '+r.tag_name);
  }
  return {tag:r.tag_name,name,url:repo+'/releases/download/'+r.tag_name+'/'+name};
}
function verifyDigest(checksum, archiveName, digest) {
  if (checksum.trim() !== digest+'  '+archiveName) throw new Error('SHA-256 mismatch or invalid checksum');
}
async function response(url) {
  const res = await fetch(url,{signal:AbortSignal.timeout(120000),headers:{'User-Agent':'Cloudpiercer-install','Accept':'application/json, */*'}});
  if (!res.ok) throw new Error('Download failed: HTTP '+res.status+' '+url);
  return res;
}
function run(exe,args,options={}) {
  const r = spawnSync(exe,args,{stdio:'inherit',...options});
  if (r.error) throw r.error;
  if (r.status !== 0) throw new Error(exe+' exited '+r.status);
}
async function main() {
  if (!process.stdin.isTTY) throw new Error('Use an interactive terminal.');
  const platform=target(process.platform,process.arch);
  const tag=process.env.CLOUDPIERCER_DEVICE_TAG;
  if (tag && !/^device-[0-9a-f]{40}$/.test(tag)) throw new Error('Expected a Phase 1 device-<SHA> tag');
  const api='https://api.github.com/repos/uichat-mira/cloudpiercer/releases';
  const data=await (await response(tag?api+'/tags/'+tag:api+'?per_page=100')).json();
  const release=selectRelease(tag?[data]:data,tag,platform);
  console.log('Downloading '+release.tag+' ('+platform+')');
  const tmp=fs.mkdtempSync(path.join(os.tmpdir(),'cloudpiercer-'));
  try {
    const zip=path.join(tmp,release.name+'.zip');
    const res=await response(release.url+'.zip');
    await pipeline(Readable.fromWeb(res.body),fs.createWriteStream(zip,{flags:'wx',mode:0o600}));
    const hash=crypto.createHash('sha256');
    for await (const chunk of fs.createReadStream(zip)) hash.update(chunk);
    verifyDigest(await (await response(release.url+'.sha256')).text(),path.basename(zip),hash.digest('hex'));
    const out=path.join(tmp,'package');fs.mkdirSync(out);
    if(process.platform==='win32') {
      run('powershell.exe',['-NoProfile','-NonInteractive','-Command','Expand-Archive -LiteralPath $env:CP_ZIP -DestinationPath $env:CP_OUT'],{env:{...process.env,CP_ZIP:zip,CP_OUT:out}});
    } else {
      run('unzip',['-q',zip,'-d',out]);
    }
    if(fs.readFileSync(path.join(out,'REVISION'),'utf8').trim()!==release.tag.slice(7)) throw new Error('Release revision mismatch');
    const exe=path.join(out,process.platform==='win32'?'cloudpiercer.exe':'cloudpiercer');
    if(process.platform!=='win32')fs.chmodSync(exe,0o700);
    run(exe,['device-setup']);
  } finally { fs.rmSync(tmp,{recursive:true,force:true}); }
}
module.exports={target,selectRelease,verifyDigest};
if(require.main===module)main().catch(e=>{console.error('Cloudpiercer installation failed: '+e.message);process.exitCode=1;});
