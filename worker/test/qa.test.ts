import assert from 'node:assert/strict';
import { chmodSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test, type TestContext } from 'node:test';
import { browserMissing, runID, runQA, type Attempt } from '../src/qa.ts';

// 가짜 uiqa. 받은 명령과 환경을 남기고 진짜와 같은 자리에 결과를 쓴다. plan은 명령마다의 종료 코드다.
const fake = `#!${process.execPath}
const fs = require('node:fs');
const [command, , id, ...rest] = process.argv.slice(2);
const dir = 'out/' + id;
const plan = JSON.parse(fs.readFileSync('plan.json', 'utf8'));
fs.appendFileSync(dir + '/calls.jsonl', JSON.stringify({ command, rest, env: process.env }) + '\\n');
console.log('화면 문구');
if (command === 'run') {
  fs.writeFileSync(dir + '/selection.json', JSON.stringify({ mode: 'approved' }));
  fs.writeFileSync(dir + '/_raw/report.json', JSON.stringify(plan.report ?? { suites: [] }));
}
if (command === 'judge' && plan.results) fs.writeFileSync(dir + '/results.json', JSON.stringify({ run_id: plan.id ?? id, results: plan.results }));
if (plan.hang === command) setInterval(() => {}, 1000);
else process.exit(plan[command] ?? 0);
`;
const pass = { tc: 'demo-open', attempt: 0, verdict: 'pass', reasons: [], started_at: '2026-12-31T00:00:00Z', duration_ms: 1 };
const first: Attempt = { taskId: 'ui-qa:schedule:nightly:2026-12-23T20:00:00Z', workflowRunId: 'r1', activityId: '5', attempt: 1 };
const go = new AbortController().signal;

function setup(t: TestContext, plan: object) {
  const root = mkdtempSync(join(tmpdir(), 'uiqa-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  writeFileSync(join(root, 'uiqa'), fake);
  chmodSync(join(root, 'uiqa'), 0o755);
  writeFileSync(join(root, 'plan.json'), JSON.stringify(plan));
  const paths = { root, uiqa: join(root, 'uiqa'), demo: join(root, 'demo') };
  const dir = (a: Attempt) => join(root, 'out', runID(a));
  const calls = (a: Attempt) => readFileSync(join(dir(a), 'calls.jsonl'), 'utf8').trim().split('\n').map((l) => JSON.parse(l));
  return { paths, dir, calls };
}

test('실행, 판정, 증거를 차례로 부르고 판정을 돌려준다', async (t) => {
  const { paths, dir, calls } = setup(t, { results: [pass] });
  assert.deepEqual(await runQA(paths, first, 21801, go), { mode: 'approved', results: [pass] });
  assert.deepEqual(calls(first).map((c) => [c.command, ...c.rest]), [['run', '--seed-when-empty'], ['judge'], ['evidence']]);
  assert.deepEqual(JSON.parse(readFileSync(join(dir(first), 'task.json'), 'utf8')), first);
});

test('명령에는 정한 환경 변수만 넘기고 임시 폴더는 지운다', async (t) => {
  const { paths, calls } = setup(t, { results: [pass] });
  const secrets = { WORKER_DATABASE_PASSWORD_FILE: 'x', TEMPORAL_CODEC_KEYRING_FILE: 'x', PGUSER: 'x', TEMPORAL_ADDRESS: 'x' };
  Object.assign(process.env, secrets);
  t.after(() => Object.keys(secrets).forEach((name) => delete process.env[name]));
  await runQA(paths, first, 21801, go);
  const [{ env }] = calls(first);
  const allowed = ['PATH', 'HOME', 'LANG', 'LC_ALL', 'TZ', 'PLAYWRIGHT_BROWSERS_PATH', 'TMPDIR', 'UIQA_PORT', 'UIQA_DEMO_BIN'];
  // __CF_*는 macOS가 프로세스에 직접 넣는다.
  assert.deepEqual(Object.keys(env).filter((name) => !allowed.includes(name) && !name.startsWith('__CF')), []);
  assert.deepEqual([env.UIQA_PORT, env.UIQA_DEMO_BIN], ['21801', paths.demo]);
  assert.equal(existsSync(env.TMPDIR), false);
});

test('같은 작업을 다시 불러도 증거 폴더가 다르다', async (t) => {
  const { paths, dir } = setup(t, { results: [pass] });
  // 재시도, 자리를 잃고 다시 부른 활동(시도 번호가 다시 1), 이어진 실행
  const again = [{ ...first, attempt: 2 }, { ...first, activityId: '9' }, { ...first, workflowRunId: 'r2' }];
  await Promise.all([first, ...again].map((a, i) => runQA(paths, a, 21801 + i, go)));
  const names = readdirSync(join(paths.root, 'out'));
  assert.equal(names.length, 4);
  assert.equal(new Set(names.map((n) => n.split('-')[0])).size, 1, '같은 작업은 앞부분이 같다');
  // 이미 있는 폴더에는 쓰지 않는다.
  const before = readFileSync(join(dir(first), 'calls.jsonl'), 'utf8');
  await assert.rejects(runQA(paths, first, 21801, go), { code: 'EEXIST' });
  assert.equal(readFileSync(join(dir(first), 'calls.jsonl'), 'utf8'), before);
});

test('실행 id는 uiqa의 형식에 맞는다', () => {
  for (const taskId of ['ui-qa:github:../../x', '!'.repeat(400)]) {
    const id = runID({ ...first, taskId, attempt: 1000 });
    assert.match(id, /^[a-z0-9][a-z0-9-]{0,39}$/);
  }
});

const retry = { type: 'external_error', nonRetryable: false };
const launch = { errors: [{ message: 'Error: browserType.launch: Executable does not exist' }] };
const report = (...results: object[]) => ({ suites: [{ suites: [{ specs: results.map((r) => ({ tests: [{ results: [r] }] })) }] }] });
for (const [name, plan, message] of [
  ['실행하지 못함', { run: 3, results: [pass] }, /uiqa run의 종료 코드 3\./],
  ['판정을 쓰지 못함', { judge: 4, results: [pass] }, /uiqa judge의 종료 코드 4\./],
  ['증거를 모으지 못함', { evidence: 4, results: [pass] }, /uiqa evidence의 종료 코드 4\./],
  ['판정이 빔', { judge: 3, results: [] }, /판정한 TC가 없음/],
  ['다른 실행의 판정', { results: [pass], id: 'other' }, /판정한 TC가 없음/],
  ['브라우저가 없음', { run: 1, results: [pass], report: report(launch, launch) }, /브라우저가 시작하지 않음/],
] as const) {
  test(`다시 시도할 오류: ${name}`, async (t) => {
    const { paths } = setup(t, plan);
    await assert.rejects(runQA(paths, first, 21801, go), (err: Error) => {
      assert.partialDeepStrictEqual({ ...err }, retry);
      assert.match(err.message, message);
      assert.doesNotMatch(err.message, /화면 문구|Executable/);
      return true;
    });
  });
}

test('실패한 테스트와 판정하지 못한 TC는 오류가 아니다', async (t) => {
  const { paths } = setup(t, { run: 1, judge: 3, results: [{ ...pass, verdict: 'undecidable' }], report: report(launch, { errors: [{ message: '화면' }] }) });
  assert.equal((await runQA(paths, first, 21801, go)).results[0]?.verdict, 'undecidable');
});

test('브라우저 오류의 판별', () => {
  assert.equal(browserMissing(report(launch)), true);
  assert.equal(browserMissing(report(launch, { errors: [] })), false);
  assert.equal(browserMissing({ suites: [] }), false);
});

test('멈추면 다음 명령을 부르지 않고 임시 폴더를 지운다', async (t) => {
  const { paths, dir, calls } = setup(t, { hang: 'run', results: [pass] });
  const stop = new AbortController();
  const running = runQA(paths, first, 21801, stop.signal);
  running.catch(() => {});
  while (!existsSync(join(dir(first), '_raw', 'report.json'))) await new Promise((r) => setTimeout(r, 20));
  stop.abort(new Error('취소'));
  await assert.rejects(running, /취소/);
  assert.equal(calls(first).length, 1);
  assert.equal(existsSync(calls(first)[0].env.TMPDIR), false);
});
