import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test, type TestContext } from 'node:test';
import { setTimeout as sleep } from 'node:timers/promises';
import { processes, run } from '../src/process.ts';

function setup(t: TestContext) {
  const dir = mkdtempSync(join(tmpdir(), 'uiqa-test-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const output = openSync(join(dir, 'out.log'), 'a');
  const command = (script: string, ...args: string[]) => ({
    file: process.execPath, args: ['-e', script, ...args], cwd: dir, env: { PATH: process.env.PATH, DIR: dir }, mark: 'DIR', output,
  });
  const pid = async (name: string) => {
    for (const path = join(dir, name); ; await sleep(20)) {
      if (existsSync(path) && readFileSync(path, 'utf8')) return Number(readFileSync(path, 'utf8'));
    }
  };
  return { command, pid, dir };
}
const alive = async (pid: number) => (await processes()).some((p) => p.pid === pid && !p.dead);

// Playwright처럼 자식을 새 세션으로 띄우고, 부모와 자식 모두 SIGTERM을 무시한다.
const child = `
  const fs = require('node:fs');
  process.on('SIGTERM', () => {});
  fs.writeFileSync(process.env.DIR + '/child', String(process.pid));
  setInterval(() => {}, 1000);`;
const parent = `
  const { spawn } = require('node:child_process');
  process.on('SIGTERM', () => {});
  spawn(process.execPath, ['-e', process.argv[1]], { detached: true, stdio: 'ignore' }).unref();`;

test('종료 코드를 돌려준다', async (t) => {
  const { command } = setup(t);
  assert.equal(await run(command('process.exit(3)'), new AbortController().signal), 3);
});

test('시작하지 못하면 실패한다', async (t) => {
  const { command } = setup(t);
  await assert.rejects(run({ ...command(''), file: '/없는/명령' }, new AbortController().signal), { code: 'ENOENT' });
});

test('이미 끊긴 신호면 시작하지 않는다', async (t) => {
  const { command } = setup(t);
  await assert.rejects(run({ ...command(''), file: '/없는/명령' }, AbortSignal.abort(new Error('취소'))), /취소/);
});

test('멈추면 새 세션의 자식까지 15초 안에 끝난 뒤 돌아온다', async (t) => {
  const { command, pid } = setup(t);
  const stop = new AbortController();
  const running = run(command(`${parent} setInterval(() => {}, 1000)`, child), stop.signal);
  running.catch(() => {});
  const grandchild = await pid('child');
  const at = performance.now();
  stop.abort(new Error('취소'));
  await assert.rejects(running, /취소/);
  assert.ok(performance.now() - at < 15_000);
  assert.equal(await alive(grandchild), false);
});

test('부모만 끝나고 남은 자식도 끝낸다', async (t) => {
  const { command, pid } = setup(t);
  // 자식이 뜬 뒤 기억할 시간을 두고 부모만 끝난다.
  const running = run(command(`${parent} setTimeout(() => process.exit(1), 1500)`, child), new AbortController().signal, 50);
  const grandchild = await pid('child');
  assert.equal(await running, 1);
  assert.equal(await alive(grandchild), false);
});

// 중간 부모는 자식을 띄우고 바로 끝난다. 도는 동안 훑는 일은 없다.
for (const [name, options] of [
  ['표식이 없는 같은 그룹', `{ env: { DIR: '.' }, stdio: 'ignore' }`],
  ['표식이 있는 새 세션', `{ detached: true, stdio: 'ignore' }`],
] as const) {
  test(`훑기 전에 부모가 끝난 자식도 끝낸다: ${name}`, async (t) => {
    const { command, pid } = setup(t);
    const middle = `require('node:child_process').spawn(process.execPath, ['-e', process.argv[1]], ${options}).unref();`;
    const root = `
      require('node:child_process').spawnSync(process.execPath, ['-e', process.argv[1], process.argv[2]]);
      require('node:fs').writeFileSync(process.env.DIR + '/orphaned', '1');
      setInterval(() => {}, 1000);`;
    const stop = new AbortController();
    const running = run(command(root, middle, child), stop.signal, 60_000);
    running.catch(() => {});
    const grandchild = await pid('child');
    t.after(() => alive(grandchild).then((yes) => yes && process.kill(grandchild, 'SIGKILL')));
    await pid('orphaned');
    stop.abort(new Error('취소'));
    await assert.rejects(running, /취소/);
    assert.equal(await alive(grandchild), false);
  });
}

for (const [name, script] of [
  ['계속', 'exit 1'],
  ['처음만', '[ -e "$0.used" ] && exec /bin/ps "$@"; : > "$0.used"; exit 1'],
] as const) {
  test(`ps가 ${name} 실패해도 띄운 것을 끝내고 실패한다`, async (t) => {
    const { command, dir } = setup(t);
    const beat = join(dir, 'beat');
    const read = () => (existsSync(beat) ? readFileSync(beat, 'utf8') : '');
    // 끝내지 못했을 때 남지 않도록 20초 뒤에는 스스로 끝난다.
    const given = command(`setInterval(() => require('node:fs').appendFileSync(process.env.DIR + '/beat', '.'), 50); setTimeout(() => process.exit(), 20_000)`);
    writeFileSync(join(dir, 'ps'), `#!/bin/sh\n${script}\n`, { mode: 0o755 });
    const path = process.env.PATH;
    process.env.PATH = dir;
    try {
      await assert.rejects(run(given, new AbortController().signal), { code: 1 });
    } finally {
      process.env.PATH = path;
    }
    const before = read();
    await sleep(2000);
    assert.equal(read(), before);
  });
}

test('띄우지 않은 프로세스는 건드리지 않는다', async (t) => {
  const { command } = setup(t);
  const other = setup(t);
  const stopOther = new AbortController();
  const running = run(other.command(`${child}`), stopOther.signal);
  running.catch(() => {});
  const pid = await other.pid('child');
  await run(command('process.exit(0)'), new AbortController().signal);
  const stop = AbortSignal.timeout(300);
  await assert.rejects(run(command('setInterval(() => {}, 1000)'), stop));
  assert.equal(await alive(pid), true);
  stopOther.abort(new Error('끝'));
  await assert.rejects(running, /끝/);
});
