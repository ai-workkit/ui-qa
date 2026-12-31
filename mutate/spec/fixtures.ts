// spec의 expect를 감싸 호출을 기록하고 기대값 하나를 뒤집는다.
// uiqa mutate-spec이 e2e/ 사본의 tests/fixtures.ts 자리에 넣고, 원래 파일은 fixtures.original.ts로 옮긴다.
import { appendFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { expect as original, test } from './fixtures.original';

const log = join(import.meta.dirname, '../../out', process.env.UIQA_RUN_ID!, '_raw/flips.jsonl');
// {"call": 몇 번째 단언, "value": 몇 번째 값}. 없으면 기록만 한다.
const flip: { call: number; value: number } | undefined = JSON.parse(process.env.UIQA_FLIP ?? 'null') ?? undefined;

const record = (line: object) => appendFileSync(log, JSON.stringify(line) + '\n');

type Place = { file: string; line: number; column: number };

// 부른 쪽의 위치. Playwright가 소스맵으로 원래 줄 번호를 돌려준다.
function caller(): Place {
  const frame = new Error().stack!.split('\n')[3] ?? '';
  const at = /([^()\s]+):(\d+):(\d+)\)?$/.exec(frame);
  if (!at) throw new Error(`단언의 위치를 읽지 못함: ${JSON.stringify(frame)}`);
  return { file: relative(import.meta.dirname, at[1].replace(/^file:\/\//, '')), line: Number(at[2]), column: Number(at[3]) };
}

const calls = new WeakMap<object, number>();

function wrap(assertions: object, place: Place, chain: string): object {
  return new Proxy(assertions, {
    get(target, key) {
      const member = Reflect.get(target, key);
      const name = chain + String(key);
      if (typeof member !== 'function') {
        return typeof member === 'object' && member !== null ? wrap(member, place, `${name}.`) : member;
      }
      return (...args: unknown[]) => {
        const info = test.info();
        const call = calls.get(info) ?? 0;
        calls.set(info, call + 1);
        const [expected, ...options] = args;
        const list = Array.isArray(expected) ? expected : [expected];
        // 값을 바꾼 것이 곧 반대 기대인 모양만 뒤집는다. not은 다른 값이어도 통과하는 것이 맞다.
        const values = chain === '' && list.length > 0 && list.every((v) => typeof v === 'string') ? list : null;
        record({ kind: 'call', call, ...place, matcher: name, values });
        const assert = (value: unknown) => member.call(target, value, ...options);
        if (flip?.call !== call || !values) return member.apply(target, args);

        const flipped = values.with(flip.value, `${values[flip.value]}_mutated`);
        record({ kind: 'flipped', call, ...place, value: flip.value, before: values[flip.value], after: flipped[flip.value] });
        // 같은 화면에서 원래 값이 통과해야 뒤집은 값 때문에 실패한 것이다.
        const caught = () => record({ kind: 'caught', call });
        const swapped = Array.isArray(expected) ? flipped : flipped[0];
        try {
          const result = assert(swapped);
          if (typeof result?.then !== 'function') return result;
          return result.then(undefined, async (error: unknown) => {
            await Promise.resolve(assert(expected)).then(caught, () => {});
            throw error;
          });
        } catch (error) {
          try {
            assert(expected);
            caught();
          } catch {
            // 원래 값도 실패하면 caught를 남기지 않는다.
          }
          throw error;
        }
      };
    },
  });
}

// soft, poll처럼 감싸지 않은 것을 조용히 지나치면 재지 않은 단언이 빠지므로 실패시킨다.
export const expect = new Proxy(original, {
  apply: (target, self, args) => wrap(Reflect.apply(target, self, args), caller(), ''),
  get(_, key) {
    throw new Error(`expect.${String(key)}는 뒤집기를 지원하지 않음`);
  },
});
export { test };
