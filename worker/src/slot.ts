// 실행 자리의 임대를 갱신한다. bot-runtime의 budget.Slots.Hold와 같은 규칙이다.
import { performance } from 'node:perf_hooks';
import { slotLost } from './errors.ts';

export type Renew = (holder: string) => Promise<boolean>;

export type Hold = {
  renew: Renew;
  heartbeat: () => void;
  signal: AbortSignal;
  onRenewError: (err: unknown) => void;
  every?: number;
  grace?: number;
};

// hold는 임대를 갱신하며 run을 부른다. 자리를 잃으면 run의 signal이 slot_lost로 끊긴다.
// grace는 갱신을 부르기 시작한 때부터 센다. 임대(60초)가 끝나기 전에 브라우저를 끝낼 시간이 남는다.
export async function hold<T>(
  { renew, heartbeat, signal, onRenewError, every = 15_000, grace = 45_000 }: Hold,
  holder: string,
  run: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  const lost = new AbortController();
  const lose = () => lost.abort(slotLost());
  let expiry: NodeJS.Timeout | undefined;
  const extend = (from: number) => {
    clearTimeout(expiry);
    expiry = setTimeout(lose, from + grace - performance.now());
  };

  const first = performance.now();
  if (!(await renew(holder))) throw slotLost();
  extend(first);

  let done = false;
  let calling = false;
  const beat = setInterval(async () => {
    heartbeat();
    if (calling) return;
    calling = true;
    const from = performance.now();
    try {
      const renewed = await renew(holder);
      if (done) return;
      if (renewed) extend(from);
      else lose();
    } catch (err) {
      onRenewError(err);
    } finally {
      calling = false;
    }
  }, every);
  try {
    return await run(AbortSignal.any([signal, lost.signal]));
  } finally {
    done = true;
    clearInterval(beat);
    clearTimeout(expiry);
  }
}
