import assert from 'node:assert/strict';
import { test } from 'node:test';
import { CancelledFailure } from '@temporalio/common';
import { execute, type Call, type Deps } from '../src/activity.ts';
import { runID, type QA, type Result } from '../src/qa.ts';
import { external, task } from './golden.ts';

const pass: Result = { tc: 'demo-open', attempt: 0, verdict: 'pass', reasons: [], started_at: new Date().toISOString(), duration_ms: 5 };
const ok: QA = { mode: 'approved', results: [pass] };

function setup(deps: Partial<Deps> = {}, signal = new AbortController().signal) {
  const logs: string[] = [];
  const log = (message: string, attrs?: object) => void logs.push(`${message} ${JSON.stringify(attrs)}`);
  const ran: number[] = [];
  const all: Deps = { renew: async () => true, qa: async (_, port) => (ran.push(port), ok), ports: [21801, 21802], ...deps };
  const call: Call = { workflowRunId: 'r1', activityId: '5', attempt: 1, signal, heartbeat() {}, log: { info: log, warn: log } };
  return { deps: all, call, logs, ran, execute: (doc: unknown, holder: unknown = 'H') => execute(all, call, holder, doc) };
}
// 끊길 때까지 도는 실행
const endless: Deps['qa'] = (_, __, signal) => new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason)));

test('판정을 출력과 기록으로 돌려준다', async () => {
  const s = setup();
  const given = task();
  const { output, run } = await s.execute(given);
  assert.equal(output.body, 'TC 1건 통과');
  assert.equal(output.task_id, given.task_id);
  const id = runID({ taskId: given.task_id, workflowRunId: 'r1', activityId: '5', attempt: 1 });
  assert.equal(run.attrs['bot.output_ref'], `out/${id}`);
  assert.deepEqual(s.deps.ports.toSorted(), [21801, 21802]);
});

const { body: _, ...withoutBody } = external('pull-request.task.json').input;
for (const [name, doc, message] of [
  ['다른 봇', task({ bot_id: 'pr-review' }), /다른 봇/],
  ['task.v1 위반', task({ budget: { max_tokens: 0 } }), /task\.v1에 맞지 않음/],
  ['작업이 없음', undefined, /task\.v1에 맞지 않음/],
  ['body_ref', { ...external('pull-request.task.json'), input: { ...withoutBody, body_ref: { uri: 's3://bucket/key', sha256: 'a'.repeat(64), size: 200000 } } }, /body_ref/],
  ['PR 이벤트', { ...external('pull-request.task.json'), deadline: task().deadline }, /GitHub 이벤트/],
  ['PR의 댓글', { ...external('pull-request.task.json'), deadline: task().deadline, event_ref: { ...external('pull-request.task.json').event_ref, type: 'issue_comment.created' } }, /GitHub 이벤트/],
] as const) {
  test(`받지 않는 작업: ${name}`, async () => {
    const s = setup({ renew: () => assert.fail('자리를 갱신함') });
    await assert.rejects(s.execute(doc), { type: 'external_task', nonRetryable: true, message });
    assert.deepEqual(s.ran, []);
  });
}

test('holder가 없으면 받지 않는다', async () => {
  await assert.rejects(setup().execute(task(), ''), { type: 'external_task' });
});

test('deadline이 지난 작업은 자리를 갱신하지 않고 끝낸다', async () => {
  const s = setup({ renew: () => assert.fail('자리를 갱신함') });
  await assert.rejects(s.execute(task({}, -1)), { type: 'external_timeout', nonRetryable: true, message: /deadline/ });
});

test('자리가 없으면 실행하지 않는다', async () => {
  const s = setup({ renew: async () => false });
  await assert.rejects(s.execute(task()), { type: 'slot_lost', nonRetryable: true });
  assert.deepEqual(s.ran, []);
  assert.equal(s.deps.ports.length, 2);
});

test('도는 중에 자리를 잃으면 멈춘다', async () => {
  let calls = 0;
  const s = setup({ renew: async () => ++calls === 1, qa: endless, every: 10 });
  await assert.rejects(s.execute(task()), { type: 'slot_lost', nonRetryable: true });
  assert.equal(s.deps.ports.length, 2);
});

test('budget과 deadline 중 짧은 쪽이 상한이다', async () => {
  const budget = (timeout_seconds: number) => ({ budget: { max_tokens: 0, timeout_seconds } });
  const s = setup({ qa: endless });
  await assert.rejects(s.execute(task(budget(1), 3600)), { type: 'external_timeout', nonRetryable: true, message: '실행 시간이 1초를 넘음' });
  await assert.rejects(s.execute(task(budget(900), 0.3)), { type: 'external_timeout', message: '작업의 deadline이 지남' });
});

test('취소는 취소로, 워커 종료는 다시 시도할 오류로 알린다', async () => {
  for (const [reason, want] of [
    ['CANCELLED', { name: 'CancelledFailure' }],
    ['WORKER_SHUTDOWN', { type: 'external_error', nonRetryable: false }],
  ] as const) {
    const stop = new AbortController();
    const s = setup({ qa: endless }, stop.signal);
    const running = s.execute(task());
    setImmediate(() => stop.abort(new CancelledFailure(reason)));
    await assert.rejects(running, want);
  }
});

test('모르는 오류의 문구는 Temporal과 로그에 남기지 않는다', async () => {
  for (const deps of [
    { qa: () => Promise.reject(Object.assign(new Error('화면 문구'), { code: 'EACCES' })) },
    { renew: () => Promise.reject(new Error('화면 문구')) },
  ]) {
    const s = setup(deps);
    await assert.rejects(s.execute(task()), (err: Error & { cause?: unknown }) => {
      assert.partialDeepStrictEqual({ ...err }, { type: 'external_error', nonRetryable: false });
      assert.doesNotMatch(`${err.stack} ${err.cause}`, /화면 문구/);
      return true;
    });
    assert.doesNotMatch(s.logs.join(), /화면 문구/);
  }
});

test('출력이 output.v1에 맞지 않으면 external_output이다', async () => {
  const results = Array.from({ length: 1000 }, (_, i) => ({ ...pass, tc: `${'a'.repeat(50)}-${i}`, verdict: 'fail' as const }));
  const s = setup({ qa: async () => ({ mode: 'approved', results }) });
  await assert.rejects(s.execute(task()), { type: 'external_output', nonRetryable: true, message: /\/body maxLength/ });
});

test('동시에 도는 활동은 다른 포트를 쓴다', async () => {
  const ports: number[] = [];
  const s = setup({ qa: async (_, port) => (ports.push(port), await new Promise((r) => setTimeout(r, 20)), ok) });
  await Promise.all([s.execute(task()), s.execute(task())]);
  assert.deepEqual(ports.sort(), [21801, 21802]);
  await assert.rejects(setup({ ports: [] }).execute(task()), { type: 'external_error' });
});
