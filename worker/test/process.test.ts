import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, openSync, readFileSync, rmSync } from 'node:fs';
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
    file: process.execPath, args: ['-e', script, ...args], cwd: dir, env: { PATH: process.env.PATH, DIR: dir }, output,
  });
  const pid = async (name: string) => {
    for (const path = join(dir, name); ; await sleep(20)) {
      if (existsSync(path) && readFileSync(path, 'utf8')) return Number(readFileSync(path, 'utf8'));
    }
  };
  return { command, pid };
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
