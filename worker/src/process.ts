// 명령을 실행하고, 끝나거나 멈출 때 그 명령이 띄운 프로세스까지 모두 끝낸다.
import { execFile, spawn } from 'node:child_process';
import { once } from 'node:events';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';

type Proc = { pid: number; ppid: number; dead: boolean; started: string };
// 본 프로세스의 시작 시각. pid가 다른 프로세스에 다시 쓰였는지 구분한다.
type Seen = Map<number, string>;

const ps = promisify(execFile);

export async function processes(): Promise<Proc[]> {
  const { stdout } = await ps('ps', ['-A', '-o', 'pid=,ppid=,stat=,lstart='], {
    env: { PATH: process.env.PATH, LC_ALL: 'C' },
    maxBuffer: 1 << 24,
  });
  return stdout.split('\n').flatMap((line) => {
    const m = /^\s*(\d+)\s+(\d+)\s+(\S+)\s+(.+?)\s*$/.exec(line);
    return m ? [{ pid: Number(m[1]), ppid: Number(m[2]), dead: m[3]!.startsWith('Z'), started: m[4]! }] : [];
  });
}

// track은 seen에 있는 프로세스의 자손을 seen에 더하고, 살아 있는 것의 pid를 돌려준다.
async function track(seen: Seen): Promise<number[]> {
  const all = await processes();
  const live = new Set(all.filter((p) => !p.dead && seen.get(p.pid) === p.started).map((p) => p.pid));
  for (let size = -1; size !== live.size; ) {
    size = live.size;
    for (const p of all) {
      if (!p.dead && live.has(p.ppid) && !live.has(p.pid)) {
        live.add(p.pid);
        seen.set(p.pid, p.started);
      }
    }
  }
  return [...live];
}

function signalAll(pids: Iterable<number>, signal: NodeJS.Signals) {
  for (const pid of pids) {
    try {
      process.kill(pid, signal);
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'ESRCH') throw err;
    }
  }
}

// killAll은 seen과 그 자손을 모두 끝내고, 끝난 것을 확인한 뒤 돌아온다.
// Playwright는 브라우저와 데모 서버를 새 세션으로 띄워 프로세스 그룹으로는 닿지 않는다.
// 먼저 모두 세워 새 자식이 생기거나 부모가 먼저 끝나 자식을 놓치는 일을 막는다.
async function killAll(seen: Seen, timeout = 10_000) {
  const stopped = new Set<number>();
  for (;;) {
    const fresh = (await track(seen)).filter((pid) => !stopped.has(pid));
    if (fresh.length === 0) break;
    signalAll(fresh, 'SIGSTOP');
    for (const pid of fresh) stopped.add(pid);
  }
  signalAll(stopped, 'SIGKILL');
  for (const until = Date.now() + timeout; (await track(seen)).length > 0; await sleep(50)) {
    if (Date.now() > until) throw new Error('띄운 프로세스가 끝나지 않음');
  }
}

export type Command = { file: string; args: string[]; cwd: string; env: NodeJS.ProcessEnv; output: number };

// run은 종료 코드를 돌려준다. signal이 끊기면 띄운 것을 모두 끝낸 뒤 signal.reason으로 실패한다.
export async function run({ file, args, cwd, env, output }: Command, signal: AbortSignal, watchEvery = 2_000): Promise<number | null> {
  signal.throwIfAborted();
  const child = spawn(file, args, { cwd, env, stdio: ['ignore', output, output] });
  const exited = once(child, 'exit') as Promise<[number | null, NodeJS.Signals | null]>;
  exited.catch(() => {});
  if (child.pid === undefined) {
    await exited; // 시작하지 못한 이유로 실패한다
    throw new Error('명령을 시작하지 못함');
  }
  const aborted = new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true }));

  const seen: Seen = new Map();
  const self = (await processes()).find((p) => p.pid === child.pid);
  if (self) seen.set(self.pid, self.started);
  // 부모가 먼저 끝난 자식은 나중에 찾을 수 없으므로 도는 동안 기억해 둔다.
  let watching: Promise<unknown> = Promise.resolve();
  const watch = setInterval(() => (watching = track(seen).catch(() => {})), watchEvery);
  try {
    await Promise.race([exited, aborted]);
  } finally {
    clearInterval(watch);
    await watching;
    await killAll(seen);
  }
  signal.throwIfAborted();
  const [code] = await exited;
  return code;
}
