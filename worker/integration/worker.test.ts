// 실제 Temporal 개발 서버, PostgreSQL, Chromium으로 워커 프로세스를 확인한다. 실행 방법은 README의 「전용 워커」.
// 저장소를 임시 폴더에 복사하고 그 사본의 seed 테스트만 느리게 고친다. 띄운 것은 끝나면 모두 멈춘다.
import assert from 'node:assert/strict';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { cpSync, createWriteStream, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, before, describe, test } from 'node:test';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { Client, Connection } from '@temporalio/client';
import { NativeConnection, Worker } from '@temporalio/worker';
import pg from 'pg';
import { QUEUE } from '../src/activity.ts';
import { PayloadCipher } from '../src/codec.ts';
import { contractDir, runViolation, type Task } from '../src/contract.ts';
import { runID } from '../src/qa.ts';
import type { Outcome } from '../src/result.ts';
import { external } from '../test/golden.ts';
import type { callExternal } from './workflow.ts';

const repo = join(import.meta.dirname, '..', '..');
const root = mkdtempSync(join(tmpdir(), 'uiqa-int-'));
const BUILD = 'integration';
const NAMESPACE = 'bot-runtime';
const children: ChildProcess[] = [];
const cleanups: (() => Promise<unknown>)[] = [];
let workerEnv: NodeJS.ProcessEnv;
let worker: ChildProcess;
let client: Client;
let admin: pg.Client;
let dbPort: number;

const freePort = () =>
  new Promise<number>((resolve) => {
    const s = createServer().listen(0, '127.0.0.1', () => {
      const { port } = s.address() as { port: number };
      s.close(() => resolve(port));
    });
  });
async function until<T>(what: string, probe: () => Promise<T | undefined | false> | T | undefined | false, timeout = 60_000): Promise<T> {
  for (const end = Date.now() + timeout; Date.now() < end; await sleep(100)) {
    const got = await probe();
    if (got) return got;
  }
  throw new Error(`기다리다 끝남: ${what}`);
}
function start(name: string, file: string, args: string[], env = process.env): ChildProcess {
  const child = spawn(file, args, { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] });
  const log = createWriteStream(join(root, `${name}.log`), { flags: 'a' });
  child.stdout!.pipe(log, { end: false });
  child.stderr!.pipe(log, { end: false });
  children.push(child);
  return child;
}
const startWorker = () => start('worker', process.execPath, ['worker/src/main.ts'], workerEnv);
const stopChild = async (child: ChildProcess, signal: NodeJS.Signals) => {
  if (child.exitCode !== null || child.signalCode !== null) return;
  child.kill(signal);
  await once(child, 'exit');
};
// 이 확인이 띄운 화면 테스트의 프로세스. 명령줄에 실행 id가 들어간다(브라우저는 임시 폴더의 이름).
const browsers = (dir = '') =>
  execFileSync('ps', ['-A', '-ww', '-o', 'pid=,command='], { encoding: 'utf8', maxBuffer: 1 << 26 })
    .split('\n')
    .filter((l) => (l.includes(join(root, 'tmp')) || l.includes(join(root, 'bin'))) && l.includes(dir));

before(async () => {
  for (const name of execFileSync('git', ['ls-files', '-co', '--exclude-standard'], { cwd: repo, encoding: 'utf8' }).trim().split('\n')) {
    cpSync(join(repo, name), join(root, name), { recursive: true });
  }
  for (const dir of ['e2e', 'worker']) symlinkSync(join(repo, dir, 'node_modules'), join(root, dir, 'node_modules'));
  mkdirSync(join(root, 'tmp'));
  mkdirSync(join(root, 'slow'));
  execFileSync('go', ['build', '-o', join(root, 'bin') + '/', './cmd/uiqa', './cmd/demo'], { cwd: repo });
  const spec = join(root, 'e2e/tests/seed.spec.ts');
  const source = readFileSync(spec, 'utf8');
  const slow = `
import { existsSync } from 'node:fs';
test.afterEach(async ({ page }) => {
  const slow = '../slow/' + process.env.UIQA_RUN_ID!.slice(0, 16);
  test.setTimeout(300_000);
  while (existsSync(slow)) await page.waitForTimeout(100);
});
`;
  writeFileSync(spec, source + slow);

  dbPort = await freePort();
  const data = join(root, 'pg');
  writeFileSync(join(root, 'admin-password'), 'admin');
  execFileSync('initdb', ['-D', data, '-U', 'admin', '-A', 'scram-sha-256', '--pwfile', join(root, 'admin-password'), '-E', 'UTF8', '--locale=C']);
  start('postgres', 'postgres', ['-D', data, '-p', String(dbPort), '-c', 'listen_addresses=127.0.0.1', '-c', 'unix_socket_directories=']);
  const connect = async (user: string, password: string) => {
    const c = new pg.Client({ host: '127.0.0.1', port: dbPort, user, password, database: 'postgres' });
    c.on('error', () => {});
    await c.connect();
    return c;
  };
  admin = await until('PostgreSQL', () => connect('admin', 'admin').catch(() => undefined));
  cleanups.push(() => admin.end());
  for (const name of ['0004_slots.sql', '0006_slot_renew.sql']) await admin.query(readFileSync(join(contractDir, 'migrations', name), 'utf8'));
  await admin.query(`CREATE ROLE external_worker LOGIN PASSWORD 'worker'; GRANT EXECUTE ON FUNCTION slot_renew(text, interval) TO external_worker`);

  const [port, http, metrics, workerMetrics, ...ports] = await Promise.all(Array.from({ length: 6 }, freePort));
  const address = `127.0.0.1:${port}`;
  start('temporal', 'temporal', [
    'server', 'start-dev', '--ip', '127.0.0.1', '--port', String(port), '--http-port', String(http), '--metrics-port', String(metrics),
    '--headless', '--namespace', NAMESPACE, '--log-level', 'error',
  ]);

  const key = () => randomBytes(32).toString('base64');
  writeFileSync(join(root, 'keyring.json'), JSON.stringify({ write: 'k1', keys: { k1: key() } }));
  writeFileSync(join(root, 'password'), 'worker\n');
  const dataConverter = {
    payloadCodecs: [await PayloadCipher.load(join(root, 'keyring.json'))],
    failureConverterPath: fileURLToPath(new URL('../src/failure-converter.ts', import.meta.url)),
  };
  const connection = await until('Temporal', () => Connection.connect({ address, connectTimeout: '2s' }).catch(() => undefined));
  cleanups.push(() => connection.close());
  client = new Client({ connection, namespace: NAMESPACE, dataConverter });
  await until('네임스페이스', () => client.workflow.count().catch(() => undefined).then((c) => c !== undefined));

  workerEnv = {
    PATH: process.env.PATH, HOME: process.env.HOME, TMPDIR: join(root, 'tmp'),
    TEMPORAL_ADDRESS: address, TEMPORAL_NAMESPACE: NAMESPACE, TEMPORAL_CODEC_KEYRING_FILE: join(root, 'keyring.json'),
    WORKER_BUILD_ID: BUILD, UIQA_WORKER_PORTS: ports.join(), WORKER_METRICS_ADDRESS: `127.0.0.1:${workerMetrics}`,
    PGHOST: '127.0.0.1', PGPORT: String(dbPort), PGUSER: 'external_worker', PGDATABASE: 'postgres', PGSSLMODE: 'disable',
    WORKER_DATABASE_PASSWORD_FILE: join(root, 'password'),
  };
  worker = startWorker();

  const native = await NativeConnection.connect({ address });
  const workflows = await Worker.create({
    connection: native, namespace: NAMESPACE, taskQueue: QUEUE, dataConverter,
    workflowsPath: fileURLToPath(new URL('./workflow.ts', import.meta.url)),
    workerDeploymentOptions: { version: { deploymentName: QUEUE, buildId: BUILD }, useWorkerVersioning: true, defaultVersioningBehavior: 'PINNED' },
  });
  const running = workflows.run();
  cleanups.unshift(async () => {
    workflows.shutdown();
    await running;
    await native.close();
  });
  await until('현재 버전', () => {
    try {
      execFileSync('temporal', [
        'worker', 'deployment', 'set-current-version', '--deployment-name', QUEUE, '--build-id', BUILD, '--yes', '--address', address, '--namespace', NAMESPACE,
      ], { stdio: 'ignore' });
      return true;
    } catch {
      return false;
    }
  });
});

after(async () => {
  if (worker) await stopChild(worker, 'SIGTERM');
  for (const f of cleanups) await f().catch((err) => console.error(err));
  for (const child of children.reverse()) await stopChild(child, 'SIGINT');
  if (process.env.KEEP) console.log(root);
  else rmSync(root, { recursive: true, force: true });
});

const nightly = external('schedule.task.json') as Task;
function call(name: string, { holders = [`H-${name}`], budget = 300, slow = false, lease = '10 minutes' } = {}) {
  const task: Task = {
    ...nightly,
    task_id: `ui-qa:schedule:${name}`,
    deadline: new Date(Date.now() + 600_000).toISOString(),
    budget: { max_tokens: 0, timeout_seconds: budget },
  };
  const prefix = runID({ taskId: task.task_id, workflowRunId: '', activityId: '', attempt: 1 }).slice(0, 16);
  const flag = join(root, 'slow', prefix);
  if (slow) writeFileSync(flag, '');
  const handle = (async () => {
    for (const h of holders) await admin.query(`SELECT slot_acquire('ui-qa', $1, 100, 100, $2)`, [h, lease]);
    return client.workflow.start<typeof callExternal>('callExternal', { args: [holders, task], taskQueue: QUEUE, workflowId: task.task_id });
  })();
  const runs = () => (existsSync(join(root, 'out')) ? readdirSync(join(root, 'out')).filter((d) => d.startsWith(prefix)) : []);
  // 테스트가 화면을 열었는지 서버 로그의 테스트 id로 안다.
  const opened = () => until(`${name}의 화면`, () => runs().some((d) => serverLog(d).includes(`${d}.demo-open`)));
  return { handle, runs, opened, quick: () => rmSync(flag, { force: true }) };
}
const serverLog = (dir: string) => {
  const path = join(root, 'out', dir, '_raw/server.jsonl');
  return existsSync(path) ? readFileSync(path, 'utf8') : '';
};
const cause = async (result: Promise<unknown>) => {
  const err = await result.then(() => assert.fail('성공함'), (e) => e);
  return err.cause?.cause ?? err.cause;
};

// 워커가 둘까지 함께 실행한다.
describe('동시에 두 작업', { concurrency: 2 }, () => {
  test('임대(60초)보다 오래 걸려도 활동 한 번으로 끝난다', async () => {
    const c = call('long', { slow: true, lease: '60 seconds' });
    const h = await c.handle;
    await sleep(70_000);
    c.quick();
    const { run } = await h.result();
    assert.ok((run.attrs['bot.latency_ms'] as number) > 60_000);
    assert.equal(c.runs().length, 1);
  });

  test('작업 하나를 끝까지 처리한다', async () => {
    const c = call('ok');
    const h = await c.handle;
    const { output, run }: Outcome = await h.result();
    assert.equal(output.body, 'TC 1건 중 1건은 사람이 확인해야 합니다: demo-open\n승인된 TC가 없어 seed 테스트만 실행했습니다');
    assert.equal(run.attrs['bot.execution_status'], 'undecidable');
    assert.equal(runViolation(run), '');
    if (process.env.RUN_OUT) writeFileSync(process.env.RUN_OUT, JSON.stringify(run));
    const [dir] = c.runs();
    assert.equal(run.attrs['bot.output_ref'], `out/${dir}`);
    assert.ok(existsSync(join(root, run.steps[0]!.attrs['bot.output_ref'] as string)), '증거 폴더가 없음');
    const history = JSON.stringify(await h.fetchHistory());
    for (const text of [output.body, 'demo-open', 'traceparent']) {
      assert.ok(!history.includes(text) && !history.includes(Buffer.from(text).toString('base64').slice(0, -4)), '히스토리에 평문이 남음');
    }
  });

  test('자리를 잃으면 멈추고, 다시 부르면 다른 폴더에 남긴다', async () => {
    const c = call('lost', { holders: ['H-lost-1', 'H-lost-2'], slow: true });
    const h = await c.handle;
    await c.opened();
    const [first] = c.runs();
    await admin.query(`DELETE FROM slot WHERE holder = 'H-lost-1'`);
    await until('첫 실행의 끝', () => c.runs().length === 2);
    assert.deepEqual(browsers(first), []);
    c.quick();
    const { run } = await h.result();
    assert.equal(c.runs().length, 2);
    assert.notEqual(run.attrs['bot.output_ref'], `out/${first}`);
  });

  test('취소하면 브라우저와 데모 서버까지 끝난 뒤 취소로 끝난다', async (t) => {
    const c = call('cancel', { slow: true });
    const h = await c.handle;
    await c.opened();
    const [dir] = c.runs();
    assert.ok(browsers(dir).some((l) => l.includes('headless')) && browsers(dir).some((l) => l.includes('bin/demo')));
    const at = performance.now();
    await h.cancel();
    await assert.rejects(h.result(), (err: Error) => /cancel/i.test(String(err.cause)));
    // 취소는 다음 heartbeat(15초 안)의 답으로 온다.
    const took = performance.now() - at;
    t.diagnostic(`취소 요청부터 끝날 때까지 ${Math.round(took)}ms`);
    assert.ok(took < 30_000);
    assert.deepEqual(browsers(dir), []);
  });

  test('상한을 넘으면 멈추고 external_timeout이다', async () => {
    const c = call('timeout', { slow: true, budget: 8 });
    const err = await cause((await c.handle).result());
    assert.deepEqual([err.type, err.nonRetryable, err.message], ['external_timeout', true, '실행 시간이 8초를 넘음']);
    assert.equal(c.runs().length, 1);
    assert.deepEqual(browsers(c.runs()[0]), []);
  });
});

test('워커의 DB 계정은 slot 표를 읽지 못한다', async () => {
  const c = new pg.Client({ host: '127.0.0.1', port: dbPort, user: 'external_worker', password: 'worker', database: 'postgres' });
  await c.connect();
  try {
    await assert.rejects(c.query('SELECT * FROM slot'), { code: '42501' });
    await assert.rejects(c.query(`SELECT slot_acquire('ui-qa', 'x', 1, 1, interval '1 minute')`), { code: '42501' });
  } finally {
    await c.end();
  }
});

test('워커를 멈추면 실행도 끝나고 새 워커가 다시 한다', async () => {
  const c = call('shutdown', { slow: true });
  const h = await c.handle;
  await c.opened();
  await stopChild(worker, 'SIGTERM');
  assert.deepEqual(browsers(), []);
  c.quick();
  worker = startWorker();
  const { run } = await h.result();
  assert.match(run.attrs['bot.output_ref'] as string, /-2$/);
});

test('워커 로그에 화면 글과 본문이 없고, 남은 프로세스와 임시 폴더가 없다', async () => {
  const log = readFileSync(join(root, 'worker.log'), 'utf8');
  assert.match(log, /화면 QA 시작/);
  assert.match(log, /실행 자리의 임대가 끝남/);
  for (const text of ['데모 상점', '사람이 확인해야', 'traceparent', 'H-lost']) assert.ok(!log.includes(text), text);
  // 사본의 명령 출력에는 화면 글이 있다. 위 확인이 빈 글자를 찾은 것이 아니다.
  const outputs = readdirSync(join(root, 'out')).map((dir) => readFileSync(join(root, 'out', dir, '_raw/command.log'), 'utf8'));
  assert.match(outputs.join(), /데모 상점/);
  assert.deepEqual(browsers(), []);
  assert.deepEqual(readdirSync(join(root, 'tmp')).filter((n) => n.startsWith('uiqa-')), []);
});
