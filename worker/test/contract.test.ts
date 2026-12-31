import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { ApplicationFailure, defaultPayloadConverter } from '@temporalio/common';
import { encodeErrorToFailure } from '@temporalio/common/internal/internal-non-workflow';
import proto from '@temporalio/proto';
import { ACTIVITY, checkTask, MAX_CONCURRENCY, QUEUE } from '../src/activity.ts';
import { contractDir, outputViolation, runViolation, taskViolation } from '../src/contract.ts';
import { badOutput, badTask, failed, slotLost, timedOut } from '../src/errors.ts';
import { failureConverter } from '../src/failure-converter.ts';
import type { Result } from '../src/qa.ts';
import { buildOutput, buildRun } from '../src/result.ts';
import { cipher, external, payload, apply } from './golden.ts';

const vectors = external('vectors.json');

test('계약 사본은 SOURCE에 적은 bot-runtime 커밋의 파일과 같다', () => {
  const [head, ...lines] = readFileSync(join(contractDir, 'SOURCE'), 'utf8').trimEnd().split('\n');
  assert.match(head!, /^# ai-workkit\/bot-runtime [0-9a-f]{40}$/);
  const files = readdirSync(contractDir, { recursive: true, withFileTypes: true })
    .filter((e) => e.isFile())
    .map((e) => join(e.parentPath, e.name).slice(contractDir.length + 1))
    .filter((name) => name !== 'SOURCE');
  // git의 blob 해시라 git ls-tree의 값과 바로 비교할 수 있다.
  const blob = (name: string) => {
    const data = readFileSync(join(contractDir, name));
    return createHash('sha1').update(`blob ${data.length}\0`).update(data).digest('hex');
  };
  assert.deepEqual(files.map((name) => `${blob(name)}  ${name}`).sort(), lines.sort());
});

test('의존성은 정확한 버전으로 적는다', () => {
  const pkg = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));
  for (const [name, version] of Object.entries({ ...pkg.dependencies, ...pkg.devDependencies })) {
    assert.match(version as string, /^\d+\.\d+\.\d+$/, name);
  }
});

test('큐, 활동 이름, 동시 활동 수', () => {
  assert.equal(QUEUE, vectors.queue);
  assert.equal(ACTIVITY, vectors.activity);
  const definition = readFileSync(join(contractDir, 'testdata/external/ui-qa.bot.yaml'), 'utf8');
  assert.match(definition, new RegExp(`^  max_concurrency: ${MAX_CONCURRENCY}$`, 'm'));
});

// 골든 기록의 단계를 판정 결과로 되돌린다.
const results = (run: any): Result[] =>
  run.steps.map((s: any) => ({
    tc: s.name,
    attempt: s.attrs['bot.uiqa.attempt'],
    verdict: s.attrs['bot.uiqa.verdict'],
    reasons: s.attrs['bot.uiqa.reason'] ? [{ code: s.attrs['bot.uiqa.reason'] }] : [],
    started_at: s.start,
    duration_ms: s.attrs['bot.latency_ms'],
  }));

assert.ok(vectors.calls.length > 0 && vectors.failures.length > 0 && vectors.runs.length > 0);
for (const v of vectors.calls) {
  test(`호출: ${v.name}`, async () => {
    const c = await cipher();
    const read = async (p: any) => defaultPayloadConverter.fromPayload((await c.decode([payload(p)]))[0]!);
    const [task, output, run] = [external(v.task), external(v.output), external(v.run)];
    assert.deepEqual(await Promise.all(v.args.map(read)), [v.holder, task]);
    assert.deepEqual(await read(v.result), { output, run });

    checkTask(task);
    const qa = { mode: 'approved', results: results(run) };
    const mine = buildOutput(task, qa);
    assert.deepEqual(mine, output);
    assert.equal(outputViolation(mine), '');

    const myRun = buildRun(task, qa, 'id', new Date(run.start), new Date(run.end));
    assert.equal(runViolation(myRun), '');
    // 골든에 있는 값은 모두 같아야 한다. 비용은 모델을 부르지 않아 적지 않는다.
    const { 'bot.cost_usd': _, ...want } = run.attrs;
    assert.partialDeepStrictEqual(myRun.attrs, want);
    assert.deepEqual(
      myRun.steps.map((s) => [s.name, Date.parse(s.start), Date.parse(s.end)]),
      run.steps.map((s: any) => [s.name, Date.parse(s.start), Date.parse(s.end)]),
    );
    myRun.steps.forEach((s, i) => assert.partialDeepStrictEqual(s.attrs, run.steps[i].attrs));
  });
}

const mine: Record<string, (message: string) => ApplicationFailure> = {
  external_timeout: timedOut, slot_lost: slotLost, external_task: badTask, external_output: badOutput, external_error: failed,
};
for (const v of vectors.failures) {
  test(`실패: ${v.name}`, async () => {
    const c = await cipher();
    const dataConverter = { payloadConverter: defaultPayloadConverter, failureConverter, payloadCodecs: [c] };
    const err = mine[v.type]!(v.message);
    assert.deepEqual([err.type, err.nonRetryable, err.message], [v.type, !v.retryable, v.message]);

    const failure = await encodeErrorToFailure(dataConverter, err);
    assert.equal(failure.applicationFailureInfo?.type, v.type);
    assert.equal(failure.applicationFailureInfo?.nonRetryable ?? false, !v.retryable);
    assert.ok(!JSON.stringify(failure).includes(v.message) && !failure.stackTrace, '문구나 스택이 평문으로 남음');

    // 골든의 암호문과 내가 쓴 암호문에서 같은 문구가 나온다.
    const golden = proto.temporal.api.failure.v1.Failure.fromObject(v.failure);
    for (const f of [golden, failure]) {
      const [plain] = await c.decode([f.encodedAttributes!]);
      assert.equal((defaultPayloadConverter.fromPayload(plain!) as { message: string }).message, v.message);
    }
  });
}

for (const v of vectors.runs) {
  test(`기록: ${v.name}`, () => {
    const base = external(v.base);
    assert.equal(runViolation(base), '');
    const wrong = runViolation(apply(base, v.patch));
    assert.equal(wrong === '', v.valid, wrong);
  });
}

test('어긋난 자리를 알리되 값은 옮기지 않는다', () => {
  const doc = { ...external('schedule.task.json'), trigger: '결제 버튼' };
  assert.match(taskViolation(doc), /^\/trigger /);
  assert.doesNotMatch(taskViolation(doc), /결제/);
});
