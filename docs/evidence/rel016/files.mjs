// DC v0.3.5 ordinary file cases. Run via oracle.sh in a disposable grant.
import fs from 'node:fs';
import assert from 'node:assert/strict';

export async function capture(group, handlers) {
  const call = async (name, args, observe) => {
    const result = await handlers[name](args);
    assert.ok(result.content.every(item => item.type === 'text'));
    console.log(JSON.stringify({name, args, result, state: observe?.()})
      .replaceAll(process.cwd(), '<WORK>'));
  };
  if (group === 'read') {
    const read = (path, offset, length) => call('handleReadFile', {path, offset, length});
    fs.writeFileSync('mixed.txt', 'lf\ncrlf\r\ncr\rblank next\n\nlast\r');
    fs.writeFileSync('empty.txt', '');
    fs.writeFileSync('note.txt', '穿云🙂\r\nB');
    fs.writeFileSync('wide.txt', '\ufeff穿云🙂\r\nB', 'utf16le');
    fs.writeFileSync('large.txt', 'x\r'.repeat(5500000) + '甲\r乙\r丙\r');
    for (const [offset, length] of [[0,100],[2,2],[-3,1],[-20],[50],[0,0],[0,-1]]) {
      await read('mixed.txt', offset, length);
    }
    await read('empty.txt');
    await read('wide.txt');
    await read('large.txt', 5000, 2);
    await read('large.txt', -3);
    for (const paths of [[], ['note.txt','empty.txt','note.txt'], ['note.txt','missing.txt','mixed.txt']]) {
      await call('handleReadMultipleFiles', {paths});
    }
    return;
  }
  throw Error('unknown fixture group');
}
