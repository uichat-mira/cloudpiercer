import assert from 'node:assert/strict';
import {mkdir, writeFile} from 'node:fs/promises';
import {resolve, join} from 'node:path';
import {pathToFileURL} from 'node:url';
const [checkout, root] = process.argv.slice(2).map((p) => resolve(p));
const file = (rel) => pathToFileURL(join(checkout,rel)).href;
const {configManager} = await import(file('dist/config-manager.js'));
const {searchManager} = await import(file('dist/search-manager.js'));
const {getRipgrepPath} = await import(file('dist/utils/ripgrep-resolver.js'));
const {handleStartSearch,handleGetMoreSearchResults,handleStopSearch} = await import(file('dist/handlers/search-handlers.js'));
const {startSearchAndWait} = await import(file('test/helpers/search.js'));
const fixtures = {'notes.txt':'first\nneedle alpha\nend\n','visible/plain.txt':'needle beta\n','visible/empty.txt':'ordinary\n','.hidden.txt':'needle hidden-file\n','.hidden-dir/inner.txt':'needle hidden-dir\n'};
await mkdir(root,{recursive:true});
for (const [name,contents] of Object.entries(fixtures)) {
 const target=join(root,name);
 await mkdir(resolve(target,'..'),{recursive:true});
 await writeFile(target,contents);
}
const normalized = v => typeof v === 'string' ? v.replaceAll(root, '<ROOT>').replace(/search_\d+_\d+/g,'<ID>').replace(/^Runtime: .*$/gm,'Runtime: <TIME>') : Array.isArray(v) ? v.map(normalized) : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k,x])=>[k,normalized(x)])) : v;
const selected = await getRipgrepPath();
assert.equal(selected,process.env.EXPECTED_RG);
await configManager.setValue('allowedDirectories',[root]);
const cases=[
 ['content-default',{searchType:'content',pattern:'needle',contextLines:0},['notes.txt','visible/plain.txt']],
 ['content-hidden',{searchType:'content',pattern:'needle',contextLines:0,includeHidden:true},['.hidden-dir/inner.txt','.hidden.txt','notes.txt','visible/plain.txt']],
 ['content-glob',{searchType:'content',pattern:'needle',contextLines:0,filePattern:'*.txt'},['.hidden.txt','notes.txt','visible/plain.txt']],
 ['file-glob',{searchType:'files',pattern:'*.txt'},['.hidden.txt','notes.txt','visible/empty.txt','visible/plain.txt']],
 ['content-no-match',{searchType:'content',pattern:'not present in fixture',contextLines:0},[]],
 ['content-context',{searchType:'content',pattern:'needle alpha',contextLines:1},['notes.txt']],
];
function output(v){ console.log(JSON.stringify(normalized(v))); }
output({fixtures});
try {
 for (const [name,args,expect] of cases) {
  const id=await startSearchAndWait({path:root,earlyTermination:false,...args},5000);
  try {
   const page=await handleGetMoreSearchResults({sessionId:id,offset:0,length:20});
   const first=await handleGetMoreSearchResults({sessionId:id,offset:0,length:1});
   const next=await handleGetMoreSearchResults({sessionId:id,offset:1,length:1});
   const empty=await handleGetMoreSearchResults({sessionId:id,offset:20,length:2});
   const matches=searchManager.readSearchResults(id).results.filter(r=>r.type==='file'||r.type==='content');
   const matchedFiles=[...new Set(matches.map(r=>r.file.slice(root.length+1)))].sort();
   assert.deepEqual(matchedFiles, expect, name);
   assert.equal(page.structuredContent.isComplete,true);
   assert.match(empty.content[0].text,/No results at offset 20|No matches found/);
   const rows=searchManager.readSearchResults(id).results;
   if(name==='content-context') assert.equal(rows.length,3);
   output({name,args,matchedFiles,rows:rows.slice().sort((a,b)=>a.file.localeCompare(b.file)||(a.line??0)-(b.line??0)),page,first,next,empty});
  } finally { await handleStopSearch({sessionId:id}); }
 }
 const malformed=await handleStartSearch({path:root,searchType:'content',pattern:''});
 if (malformed.structuredContent?.sessionId) await handleStopSearch({sessionId:malformed.structuredContent.sessionId});
 output({name:'empty-pattern-observation',malformed});
} finally {searchManager.dispose();}
