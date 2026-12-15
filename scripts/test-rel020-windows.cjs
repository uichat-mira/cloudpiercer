'use strict';
// Run inside the disposable ordinary user's real Windows logon, not an
// administrator or a mocked token. All fixtures and logs are disposable.
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { spawnSync } = require('node:child_process');
const m = JSON.parse(fs.readFileSync(process.argv[2], 'utf8').replace(/^\uFEFF/, ''));
// Start-Process -Credential can inherit the caller's environment even
// when LoadUserProfile loads the target hive. Identify the real logon SID
// and obtain its profile from Windows, never infer identity from USERPROFILE.
const system = process.env.SystemRoot || 'C:\\Windows';
const powershell = path.join(system, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
const cmd = path.join(system, 'System32', 'cmd.exe');
const identityScript = [
  "$ErrorActionPreference='Stop'",
  "$i=[Security.Principal.WindowsIdentity]::GetCurrent()",
  "$p=[Security.Principal.WindowsPrincipal]::new($i)",
  "$sid=$i.User.Value",
  "$key='HKLM:\\SOFTWARE\\Microsoft\\Windows NT\\CurrentVersion\\ProfileList\\'+$sid",
  "$profile=[Environment]::ExpandEnvironmentVariables((Get-ItemProperty -LiteralPath $key).ProfileImagePath)",
  "$o=Get-CimInstance Win32_OperatingSystem",
  "@{identity=$i.Name;sid=$sid;administrator=$p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator);profile=$profile;hiveLoaded=(Test-Path ('Registry::HKEY_USERS\\'+$sid));os=$o.Caption;version=$o.Version;architecture=$o.OSArchitecture} | ConvertTo-Json -Compress"
].join('; ');
const probe = spawnSync(powershell, ['-NoProfile','-NonInteractive','-Command',identityScript], { encoding:'utf8', timeout:30000, windowsHide:true });
if (probe.status !== 0 || probe.error) throw new Error('Windows identity probe failed: '+(probe.stderr || probe.error || probe.status));
const identity = JSON.parse(probe.stdout.replace(/^\uFEFF/,''));
const actualHome = os.userInfo().homedir;
const normalize = p => path.resolve(p).toLowerCase();
console.log(JSON.stringify({ ...identity, actualHome, inheritedProfile:process.env.USERPROFILE }));
fs.writeFileSync(path.join(m.results,'identity.json'), JSON.stringify({...identity,actualHome},null,2));
if (identity.sid !== m.sid || identity.identity.split('\\').pop().toLowerCase() !== m.account ||
    identity.administrator || !identity.hiveLoaded || !identity.profile || normalize(identity.profile) !== normalize(actualHome)) {
  throw new Error('expected ordinary user SID and loaded Windows profile');
}
const home = identity.profile;
const profileProbe = fs.mkdtempSync(path.join(home, 'rel020-profile-'));
fs.rmdirSync(profileProbe);
// Supply the verified profile to child programs, instead of inheriting the
// administrator's home, npm cache or private PATH.
const env = {};
for (const key of ['SystemRoot','SystemDrive','windir','ProgramFiles','ProgramFiles(x86)','ProgramData','CommonProgramFiles','CommonProgramFiles(x86)','PROCESSOR_ARCHITECTURE','NUMBER_OF_PROCESSORS','PATHEXT']) {
  if (process.env[key] !== undefined) env[key] = process.env[key];
}
const temp = path.join(m.root, 'tmp');
fs.mkdirSync(temp, { recursive: true });
const drive = path.parse(home).root.slice(0,-1);
Object.assign(env, {
  USERNAME:m.account, USERDOMAIN:identity.identity.split('\\')[0], USERPROFILE:home,
  HOME:home, HOMEDRIVE:drive, HOMEPATH:home.slice(drive.length),
  APPDATA:path.join(home,'AppData','Roaming'), LOCALAPPDATA:path.join(home,'AppData','Local'),
  TEMP: temp, TMP: temp, TMPDIR: temp, ComSpec:cmd,
  PATH: [path.dirname(m.node), path.dirname(m.git), ...(m.python ? [path.dirname(m.python)] : []), path.join(system, 'System32'), system, path.dirname(powershell)].join(';'),
  PUPPETEER_SKIP_DOWNLOAD: 'true', PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD: '1',
  DESKTOP_COMMANDER_DISABLE_TELEMETRY: '1', DC_FLAG_URL: 'http://127.0.0.1:9/',
  GIT_CONFIG_COUNT: '1', GIT_CONFIG_KEY_0: 'safe.directory', GIT_CONFIG_VALUE_0: m.oracle.replaceAll('\\', '/'),
  CP_DC_NODE: m.node, CP_DC_CHECKOUT: m.oracle
});
// The existing standalone graceful-shutdown fixture is Unix-only.
// Windows exercises the real native runtime through its existing in-process Device fixture.
delete env.CP_NATIVE_DEVICE_BIN;
delete env.CP_DC_ORACLE;
delete env.CP_REL018_HEAVY;
const report = [];
function run(name, exe, args, cwd, options = {}) {
  const log = path.join(m.results, name + '.log');
  const fd = fs.openSync(log, 'w');
  let p;
  const start = Date.now();
  try {
    p = spawnSync(exe, args, { cwd, env: { ...env, ...options.env }, stdio: ['ignore', fd, fd], timeout: options.timeout || 180000, windowsHide: true });
  } finally {
    fs.closeSync(fd);
  }
  const result = { name, exit: p.status, error: p.error?.message, signal: p.signal, elapsedMs: Date.now() - start };
  report.push(result);
  fs.writeFileSync(path.join(m.results, 'runs.json'), JSON.stringify(report, null, 2));
  console.log(JSON.stringify(result));
  console.log(fs.readFileSync(log, 'utf8').split(/\r?\n/).filter(x => /^(ok\s|PASS$|FAIL$|--- (PASS|FAIL|SKIP):|.*SKIPPED:)/.test(x)).slice(-12).join('\n'));
  return p.status === 0 && !p.error;
}
console.log('candidate=' + m.sha);
let ok = true;
for (const pkg of m.packages) {
  const cwd = path.join(m.repo, 'internal', pkg);
  const args = ['-test.v', '-test.count=1', '-test.timeout=180s'];
  if (pkg === 'transport') args.push('-test.run', '^TestNative(Device|Terminal)Registry$');
  const extra = pkg === 'localprocess' ? { CP_DC_ORACLE: '1' } : {};
  ok = run('native-'+pkg.replaceAll('/','-'), path.join(cwd,'rel020.test.exe'), args, cwd, { env: extra, timeout: 200000 }) && ok;
}
// Fixed source and its lockfile, no floating installation of the oracle.
if (!run('oracle-revision', m.git, ['rev-parse','HEAD'], m.oracle)) process.exit(1);
const actual = fs.readFileSync(path.join(m.results,'oracle-revision.log'),'utf8').trim();
if (actual !== 'd8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b') throw new Error('oracle SHA mismatch');
if (!run('oracle-install', cmd, ['/d','/c','npm.cmd ci --no-audit --no-fund'], m.oracle, { timeout: 600000 })) process.exit(1);
if (!run('oracle-build', cmd, ['/d','/c','npm.cmd run build'], m.oracle, { timeout: 600000 })) process.exit(1);
const cwd = path.join(m.repo,'internal','localprovider');
ok = run('sdk-differential', path.join(cwd,'rel020.test.exe'),
  ['-test.v','-test.count=1','-test.timeout=240s','-test.run','TestREL018|TestSharedDifferential'],
  cwd, { env: { CP_DC_ORACLE:'1', CP_REL018_HEAVY:'1' }, timeout: 260000 }) && ok;
// The upstream runner supplies its own isolated home, timeout and skip
// report for each original script. Office-only and retired node:local
// features are not new product acceptance requirements.
const original = [
  'test-list-sessions.js','test-process-exit.js','test-process-pagination.js',
  'test-process-wait-config.js','test-read-completed-process.js','test-terminate-process-tree.js',
  'test-process-state-detection.js','test-interact-output-cleaning.js','test-output-buffer-eviction.js',
  'test-edit-block-line-endings.js','test-edit-block-occurrences.js','test-edit-block-overlapping-matches.js','test-edit-block-range-result.js',
  'test-search-hidden-attribute.js','test-search-hidden.js','test-search-long-lines.js','test-search-utf8-chunks.js',
  'test-search-files.js','test-search-files-literal.js','test-search-file-pattern.js','test-search-files-file-pattern.js',
  'test-search-timeout.js','test-search-timeout-default.js','test-search-long-timeout.js',
  'test-search-outcome.js','test-search-failed.js','test-search-error-output.js','test-search-process-exit.js',
  'test-search-stopped-not-failed.js','test-search-ripgrep-config.js'
];
ok = run('upstream-original-scripts', m.node, ['test/run-all-tests.js','--no-build','--out',path.join(m.results,'upstream'),...original], m.oracle, { timeout: 1200000 }) && ok;
process.exitCode = ok ? 0 : 1;
