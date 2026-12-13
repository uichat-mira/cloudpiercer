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
  if (group === 'write') {
    const write = (path, content, mode) => call('handleWriteFile', mode === undefined ? {path, content} : {path, content, mode},
      () => ({[path]: fs.existsSync(path) ? fs.readFileSync(path, 'utf8') : null}));
    await write('note.txt', '穿云🙂\r\nB');
    await write('note.txt', 'discard');
    await write('note.txt', '\rC\n', 'append');
    await write('note.txt', 'lf\ncrlf\r\ncr\rlast', 'rewrite');
    await write('empty.txt', '');
    await write('empty.txt', 'filled');
    await write('new.txt', 'tail', 'append');
    await write('limit.txt', 'x\n'.repeat(50), 'rewrite');
    await write('limit.txt', 'x\n'.repeat(51), 'rewrite');
    await write('missing/child.txt', 'no', 'rewrite');
    return;
  }
  if (group === 'move') {
    const move = (source, destination) => call('handleMoveFile', {source, destination},
      () => Object.fromEntries([source, destination].map(p =>
        [p, fs.existsSync(p) ? fs.readFileSync(p, 'utf8') : null])));
    fs.mkdirSync('out');
    fs.writeFileSync('foo.txt', '穿云\r\nB');
    fs.writeFileSync('existing.txt', 'old');
    await move('foo.txt','Foo.txt');
    await move('Foo.txt','out/note.txt');
    await move('out/note.txt','missing/note.txt');
    await move('out/note.txt','existing.txt');
    await move('out/note.txt','existing.txt');
    await move('existing.txt','existing.txt');
    return;
  }
  if (group === 'bytes') {
    // Baseline only. DC has no general-purpose byte selector.
    const path = 'sample.bin';
    const sample = Buffer.from([0, 255, 13, 10]);
    fs.writeFileSync(path, sample);
    const observe = () => ({[path]: fs.readFileSync(path).toString('base64')});
    await call('handleReadFile', {path}, observe);
    await call('handleWriteFile', {path, mode: 'rewrite', content: 'AP8NCg=='}, observe);
    assert.deepEqual(fs.readFileSync(path), sample);
    return;
  }
  throw Error('unknown fixture group');
}
