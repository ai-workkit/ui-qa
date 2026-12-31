import assert from 'node:assert/strict';
import { test, type TestContext } from 'node:test';
import { hold, type Renew } from '../src/slot.ts';

// 시계를 손으로 넘긴다. 한 번 넘길 때마다 갱신의 약속이 끝나기를 기다린다.
function setup(t: TestContext, renew: Renew) {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
  const signal = new AbortController();
  const seen = { beats: 0, errors: 0 };
  let finish!: (v: string) => void;
  const running = hold(
    { renew, heartbeat: () => seen.beats++, signal: signal.signal, onRenewError: () => seen.errors++ },
    'H',
    (s) =>
      new Promise((resolve, reject) => {
        finish = resolve;
        s.addEventListener('abort', () => reject(s.reason));
      }),
  );
  running.catch(() => {});
  const settle = () => new Promise((r) => setImmediate(r));
  const pass = async (seconds: number) => {
    await settle();
    for (let i = 0; i < seconds; i++) {
      t.mock.timers.tick(1000);
      await settle();
    }
  };
  return { running, seen, signal, pass, finish: () => finish('끝') };
}
const lost = { type: 'slot_lost', nonRetryable: true };
const pending = async (p: Promise<unknown>) => assert.equal(await Promise.race([p, new Promise((r) => setImmediate(() => r('도는 중')))]), '도는 중');

test('첫 갱신이 거짓이면 실행하지 않는다', async () => {
  let ran = false;
  const o = { renew: async () => false, heartbeat() {}, signal: new AbortController().signal, onRenewError() {} };
  await assert.rejects(hold(o, 'H', async () => (ran = true)), lost);
  assert.equal(ran, false);
});

test('첫 갱신의 DB 오류는 자리를 잃은 것이 아니다', async () => {
  const o = { renew: async () => Promise.reject(new Error('db')), heartbeat() {}, signal: new AbortController().signal, onRenewError() {} };
  await assert.rejects(hold(o, 'H', async () => 1), /db/);
});

test('15초마다 heartbeat와 갱신을 이어 임대보다 오래 실행한다', async (t) => {
  let calls = 0;
  const h = setup(t, async () => (calls++, true));
  await h.pass(151);
  await pending(h.running);
  assert.deepEqual([calls, h.seen.beats], [11, 10]);
  h.finish();
  assert.equal(await h.running, '끝');
  await h.pass(60);
  assert.deepEqual([calls, h.seen.beats], [11, 10], '끝난 뒤에도 갱신함');
});

test('갱신이 거짓이면 바로 멈춘다', async (t) => {
  let calls = 0;
  const h = setup(t, async () => ++calls < 3);
  await h.pass(29);
  await pending(h.running);
  await h.pass(2);
  await assert.rejects(h.running, lost);
});

test('DB 오류는 45초까지 버티고 그 안에 성공하면 이어 간다', async (t) => {
  let calls = 0;
  const h = setup(t, async () => {
    if ([2, 3].includes(++calls)) throw new Error('db');
    return calls < 5 || Promise.reject(new Error('db'));
  });
  // 0초 성공, 15·30초 오류, 45초는 마지막 성공에서 45초라 늦다.
  await h.pass(44);
  await pending(h.running);
  assert.equal(h.seen.errors, 2);
  await h.pass(1);
  await assert.rejects(h.running, lost);
});

test('갱신이 성공하면 45초를 그 호출부터 다시 센다', async (t) => {
  let calls = 0;
  const h = setup(t, async () => (++calls <= 2 ? true : Promise.reject(new Error('db'))));
  await h.pass(59);
  await pending(h.running);
  await h.pass(1);
  await assert.rejects(h.running, lost);
});

test('갱신이 대답하지 않아도 heartbeat를 보내고 45초에 멈춘다', async (t) => {
  let calls = 0;
  const h = setup(t, () => (++calls === 1 ? Promise.resolve(true) : new Promise(() => {})));
  await h.pass(44);
  await pending(h.running);
  assert.deepEqual([calls, h.seen.beats], [2, 2]);
  await h.pass(1);
  await assert.rejects(h.running, lost);
});

test('취소는 그 이유로 멈춘다', async (t) => {
  const h = setup(t, async () => true);
  await h.pass(1);
  h.signal.abort(new Error('취소'));
  await assert.rejects(h.running, /취소/);
});
