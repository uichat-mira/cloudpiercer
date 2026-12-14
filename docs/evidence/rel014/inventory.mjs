// REL-014: source-level inventory, not a test runner or a pass report.
// Run against the fixed upstream Git object; TypeScript is DC's existing dev dependency.
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {resolve, basename} from 'node:path';
import {createHash} from 'node:crypto';

const COMMIT = 'd8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b';
const [source, builtCheckout] = process.argv.slice(2).map(x => resolve(x));
if (!source || !builtCheckout) throw new Error('usage: node inventory.mjs <DC git repository> <DC checkout with npm ci>');
const require = createRequire(resolve(builtCheckout, 'package.json'));
const ts = require('typescript');
const git = (...args) => execFileSync('git', ['-C', source, ...args], {maxBuffer: 32 * 1024 * 1024});
const resolved = git('rev-parse', COMMIT + '^{commit}').toString().trim();
if (resolved !== COMMIT) throw new Error('incorrect upstream object');
const entries = git('ls-tree', '-r', '-z', COMMIT, 'test').toString().split('\0').filter(Boolean).map(row => {
  const [metadata, path] = row.split('\t');
  const [mode, type, blob] = metadata.split(' ');
  if (type !== 'blob') throw new Error('unexpected tree entry ' + path);
  return {path, blob, mode};
});
const code = /\.(?:js|mjs|cjs|ts)$/;
const known = {
  'test/test-edit-block-line-endings.js': ['REL-017', 'ordinary LF/CRLF/CR/mixed and exact edit; 12 upstream calls in historical replay; Mac original suite rerun', '../rel014/linux-edit-evidence.zip; ../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-edit-block-occurrences.js': ['REL-017', 'occurrence count, deletion, missing match and invalid empty search; 7 historical upstream calls; Mac original suite rerun', '../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-edit-block-overlapping-matches.js': ['REL-017', 'non-overlapping count and failed edit leaves bytes unchanged; 2 historical upstream calls; Mac original suite rerun', '../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-read-multiple-files.js': ['REL-016', 'mixed text/image/PDF and partial errors: reuse text and ordinary bytes, not PDF/image specialized response; inspect each mixed subcase', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-read-file-line-breaks.js': ['REL-016', 'ordinary text line breaks; related DC fixture and Go replay, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-read-file-large-offsets.js': ['REL-016', 'large-offset and tail read; related fixture, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-write-file-line-count.js': ['REL-016', 'write/append and line counts; related 10-record oracle, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-move-file.js': ['REL-016', 'rename/move and resulting file state; related 6-record oracle, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-search-hidden.js': ['REL-018', 'ordinary text hidden file and directory filtering; subset replay', '../rel018/README.md; internal/localfs/dcgrant/search_text_test.go'],
  'test/test-search-outcome.js': ['REL-018', 'result count, pagination and lifecycle; subset replay, internal versus public result must be separated', '../rel018/README.md; internal/localfs/dcgrant/search_sessions_test.go'],
  'test/test-search-code-edge-cases.js': ['REL-018', 'empty, long lines, special characters, binary and concurrent search; remaining source assertions need targeted replay', '../rel018/README.md; internal/localfs/dcgrant/search_text_test.go'],
  'test/test-search-long-lines.js': ['REL-018', 'long-line boundary and resource behavior; inspect actual assertion mapping before claiming coverage', '../rel018/README.md'],
  'test/test-search-stopped-not-failed.js': ['REL-018', 'stop versus failure semantics; inspect actual assertion mapping before claiming coverage', '../rel018/README.md; internal/localfs/dcgrant/search_active_test.go'],
  'test/test-process-exit.js': ['REL-019', 'exit, continuation, late output; prior static comparison and Go partial fixture, original suite not yet rerun', '../rel019/unix.md; internal/outputlog/record_test.go'],
  'test/test-process-pagination.js': ['REL-019', 'absolute/tail/continuing cursor and exit; prior synthetic Go assertions, not whole process tool', '../rel019/README.md; internal/outputlog/cursor_test.go'],
  'test/test-process-wait-config.js': ['REL-019', 'wait ceiling and timeout without killing writer; prior static comparison, test public timeout behavior when integrated', '../rel019/unix.md; internal/outputlog/wait_test.go'],
  'test/test-process-state-detection.js': ['REL-019', 'interactive state detection; original assertion review and migration pending', '../rel019/session.md'],
  'test/test-read-completed-process.js': ['REL-019', 'read output of completed process; Go record fixture covers part, real public tool pending', '../rel019/README.md; internal/outputlog/record_test.go'],
  'test/test-terminate-process-tree.js': ['REL-019/020', 'real multi-level tree, ignored signal, late child and OS cleanup; existing one-child cooperative fixture is not full equivalence', '../rel019/unix.md; internal/outputlog/ptytest/lifecycle_test.go'],
  'test/integration/terminal-output-buffer-leak.js': ['REL-019', 'finite ~600 MB stream, bounded memory, eviction, newest output, responsiveness; synthetic Go cap only, original stress replay pending', '../rel019/README.md; internal/outputlog/record_test.go'],
  'test/fixtures/process-tree.js': ['REL-019/020', 'real tree fixture, direct reuse after review of platform and cleanup semantics', '../rel019/unix.md'],
};
function classify(path, imports, identifiers) {
  const name = basename(path);
  const routes = [];
  const candidate = (owner, mode, reason) => ({owner, mode, reason});
  if (known[path]) {
    const [owner, reason, evidence] = known[path];
    return {...candidate(owner, path.includes('/fixtures/') ? 'fixture' : 'mapped-subset', reason), evidence};
  }
  if (!code.test(path)) return candidate('REL-014', 'support-review', 'non-source asset; preserve reference where a retained test needs it');
  if (/^test\/helpers\//.test(path) || /^test\/fixtures\//.test(path)) {
    return candidate('REL-031 or owning module', 'support-review', 'helper/fixture; reuse only as needed by retained tests; not a standalone pass');
  }
  if (/^(?:run-|ci-|cross-test|coverage-|combined-coverage|check-coverage|map-copied|modified-test)/.test(name) || /^(?:test-(?:ci-|review-|run-ci|run-coverage|runner-|node-test-runner|select-tests|test-lists|skip-reporting|check-coverage|combined-coverage|coverage-areas|cross-test|map-copied|openai-review|claude-review))/.test(name)) {
    return candidate('REL-031', 'upstream-runner-review', 'upstream test/CI infrastructure, not a Device behavior requirement; use existing runner where useful');
  }
  if (/^test\/docker\//.test(path) || /(?:installer|install-script|setup-claude|uninstall-claude|package-ships|root-mcpb-manifest|release-alpha-promotion|offline-update|device-rollouts|ripgrep-install-folders|remote-launchers)/.test(name)) {
    return candidate('REL-023', 'non-equivalent-review', 'DC installer/package/remote rollout is not the native Device installer; extract only transferable packaging/failure behavior');
  }
  if (/(?:^test-(?:mqtt-|remote-)|^mqtt-enrollment|^remote-launchers|remote-device|remote-report|remote-supabase|threadpool-remote-dispatch)/.test(name)) {
    return candidate('REL-022', 'non-equivalent-review', 'upstream remote service is retired; do not port its protocol; consider transferable lifecycle regression only');
  }
  if (/(?:telemetry|track-installation|tracking|^test-ab-test|feature-flags|^test-redact)/.test(name)) {
    return candidate('REL-014', 'exclude-candidate', 'upstream telemetry/flags/analytics excluded; inspect for mixed retained privacy or error assertions');
  }
  if (/(?:^test-(?:pdf-|docx-|excel-|markdown-|html-preview|file-preview|widget-|ui-event|welcome-onboarding)|search-office|edit-block-range-result|write-pdf)/.test(name)) {
    return candidate('REL-014', 'exclude-candidate', 'specialized documents/UI out of scope; inspect mixed ordinary byte/file scenarios before exclusion');
  }
  if (/(?:command-check|blocked-command|blocklist|command-paths|command-runuser|command-user-shell|bash-grouped|brace-expansion|cmd-|inline-shells|posix-|powershell-parser|powershell-host|runuser-script|session-blocked|normalization-caller|shell-aware)/.test(name)) {
    return candidate('REL-019/020', 'boundary-review', 'command checker/native shell corpus: do not inherit unauthorized rejections; preserve actual authorization, native syntax and error provenance per REL-028/029');
  }
  if (/(?:allowed-directories|allowed-drive-root|symlink-security|home-directory|temp-dir)/.test(name)) routes.push('REL-015');
  if (/(?:edit-block|fuzzy|atomic-write)/.test(name)) routes.push('REL-017');
  if (/(?:search|ripgrep)/.test(name)) routes.push('REL-018');
  if (/(?:read-file|readfile|read-multiple|write-file|file-info|directory-creation|list-directory|move-file|rename-|line-count|file-handlers|enhanced_read|strip-null|svg-text|utf16|image-write|negative-offset)/.test(name)) routes.push('REL-016');
  if (/(?:process|terminal|repl|prompt-detection|interact-|list-sessions|output-buffer|shell|command-environment|program-|start-process|node-local|withtimeout|spawn-error)/.test(name)) routes.push('REL-019');
  if (/(?:windows|powershell|utf16|signal-process-group|cmd-|posix-)/.test(name)) routes.push('REL-020');
  if (/(?:client-results|conditional-tools|error-sanitization|system-info-path|transport-tool|still-loading-answers)/.test(name)) routes.push('REL-021');
  if (routes.length === 0) {
    for (const spec of imports) {
      if (/\/(?:filesystem|file-handlers|text-file|rename)/.test(spec)) routes.push('REL-016');
      if (/\/(?:edit-search-handlers|edit\.js|fuzzySearchCore)/.test(spec)) routes.push('REL-017');
      if (/\/(?:search-manager|search-handlers|search-answers|ripgrep)/.test(spec)) routes.push('REL-018');
      if (/\/(?:terminal-manager|improved-process-tools|process\.js|terminal-handlers)/.test(spec)) routes.push('REL-019');
    }
  }
  if (routes.length) return candidate([...new Set(routes)].join('/'), path.includes('/repro/') || path.includes('/integration/') ? 'regression-review' : 'migration-review', 'candidate from filename/imports; read original assertions, choose direct fixture or Go-native replay; no execution claim');
  return candidate('REL-014', 'review', 'mixed/unknown or upstream-specific implementation; inspect original source before deciding retain/exclude');
}
for (const entry of entries) {
  if (!code.test(entry.path)) {
    console.log(JSON.stringify({...entry, ...classify(entry.path, [], []), kind: 'asset', review: 'tree-only'}));
    continue;
  }
  const bytes = git('cat-file', 'blob', entry.blob);
  const source = bytes.toString('utf8');
  const sf = ts.createSourceFile(entry.path, source, ts.ScriptTarget.Latest, true, entry.path.endsWith('.ts') ? ts.ScriptKind.TS : ts.ScriptKind.JS);
  const imports = new Set(), assertions = [], testNames = [], identifiers = new Set();
  function line(node) { return sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1; }
  function visit(node) {
    if ((ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) && node.moduleSpecifier && ts.isStringLiteralLike(node.moduleSpecifier)) imports.add(node.moduleSpecifier.text);
    if (ts.isCallExpression(node)) {
      const fn = node.expression.getText(sf);
      if ((fn === 'require' || fn === 'import') && node.arguments[0] && ts.isStringLiteralLike(node.arguments[0])) imports.add(node.arguments[0].text);
      if (/^(?:assert(?:\.|$)|expect(?:\.|$)|check(?:$|[A-Z])|verify(?:$|[A-Z])|strictEqual$|deepStrictEqual$|ok$)/.test(fn)) assertions.push({line: line(node), call: fn, label: node.arguments.filter(ts.isStringLiteralLike).map(x => x.text).at(-1)?.slice(0, 200)});
      if (/^(?:test|it|describe|test\.skip|test\.only)$/.test(fn) && node.arguments[0] && ts.isStringLiteralLike(node.arguments[0])) testNames.push({line: line(node), name: node.arguments[0].text.slice(0, 200)});
      if (/^(?:handle[A-Z]|startProcess|readProcessOutput|interactWithProcess|forceTerminate|listSessions|listProcesses|callTool)/.test(fn)) identifiers.add(fn);
    }
    ts.forEachChild(node, visit);
  }
  visit(sf);
  const kind = entry.path.includes('/helpers/') ? 'helper' : entry.path.includes('/fixtures/') ? 'fixture' : entry.path.includes('/repro/') ? 'repro' : entry.path.includes('/integration/') ? 'integration' : entry.path.includes('/docker/') ? 'docker' : /^(?:test[-_.]|test\.js|.*\.test\.js)/.test(basename(entry.path)) ? 'test' : 'runner/support';
  console.log(JSON.stringify({...entry, kind, sha256: createHash('sha256').update(bytes).digest('hex'), ...classify(entry.path, [...imports], [...identifiers]), review: known[entry.path] ? 'mapped-known-subset' : 'static-triage-not-assertion-acceptance', imports: [...imports], calls: [...identifiers], testNames, assertions, parseDiagnostics: sf.parseDiagnostics.length}));
}
