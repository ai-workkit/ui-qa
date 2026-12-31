// 명령을 실행하고, 끝나거나 멈출 때 그 명령이 띄운 프로세스까지 모두 끝낸다.
import { execFile, spawn } from 'node:child_process';
import { once } from 'node:events';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';

type Proc = { pid: number; ppid: number; pgid: number; dead: boolean; started: string; marked: boolean };
// root는 띄운 명령의 pid이자 프로세스 그룹이다. mark는 자손이 물려받는 환경 변수(이름=값)다.
// seen은 본 프로세스의 시작 시각이다. pid가 다른 프로세스에 다시 쓰였는지 구분한다.
type Tree = { root: number; mark: string; seen: Map<number, string> };

const ps = promisify(execFile);

// processes는 지금 있는 프로세스를 돌려준다. mark를 주면 환경 변수에 있는지도 본다. 환경까지 읽으면 느리다.
export async function processes(mark?: string): Promise<Proc[]> {
  const columns = 'pid=,ppid=,pgid=,stat=,lstart=';
  const { stdout } = await ps('ps', mark ? ['axeww', '-o', `${columns},command=`] : ['-A', '-o', columns], {
    env: { PATH: process.env.PATH, LC_ALL: 'C' },
    maxBuffer: 1 << 26,
  });
  return stdout.split('\n').flatMap((line) => {
    const m = /^\s*(\d+)\s+(\d+)\s+(\d+)\s+(\S+)\s+(\S+\s+\S+\s+\d+\s+[\d:]+\s+\d+)/.exec(line);
    if (!m) return [];
    const [pid, ppid, pgid] = [Number(m[1]), Number(m[2]), Number(m[3])];
    return [{ pid, ppid, pgid, dead: m[4]!.startsWith('Z'), started: m[5]!, marked: mark !== undefined && line.includes(mark) }];
  });
}

// track은 띄운 명령의 그룹, 표식이 있는 프로세스, 그 자손을 seen에 더하고, 살아 있는 것의 pid를 돌려준다.
async function track({ root, mark, seen }: Tree, marks = false): Promise<number[]> {
  const all = (await processes(marks ? mark : undefined)).filter((p) => !p.dead);
  const live = new Set<number>();
  for (let size = -1; size !== live.size; ) {
    size = live.size;
    for (const p of all) {
      if (live.has(p.pid)) continue;
      if (seen.get(p.pid) === p.started || p.pgid === root || p.marked || live.has(p.ppid)) {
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

// killAll은 띄운 것을 모두 끝내고, 끝난 것을 확인한 뒤 돌아온다.
// Playwright는 브라우저와 데모 서버를 새 세션으로 띄워 프로세스 그룹만으로는 닿지 않는다. 그래서 표식으로도 찾는다.
// 먼저 모두 세워 새 자식이 생기거나 부모가 먼저 끝나 자식을 놓치는 일을 막는다.
async function killAll(tree: Tree, timeout = 10_000) {
  const stopped = new Set<number>();
  try {
    for (;;) {
      const fresh = (await track(tree, true)).filter((pid) => !stopped.has(pid));
      if (fresh.length === 0) break;
      signalAll(fresh, 'SIGSTOP');
      for (const pid of fresh) stopped.add(pid);
    }
  } catch (err) {
    signalAll([-tree.root], 'SIGKILL'); // 찾지 못해도 그룹은 끝낸다
    throw err;
  } finally {
    signalAll(stopped, 'SIGKILL');
  }
  for (const until = Date.now() + timeout; (await track(tree)).length > 0; await sleep(50)) {
    if (Date.now() > until) throw new Error('띄운 프로세스가 끝나지 않음');
  }
}

// mark는 env에서 값이 이 실행에만 쓰이는 변수의 이름이다. 새 세션으로 떠난 프로세스를 이 값으로 찾는다.
export type Command = { file: string; args: string[]; cwd: string; env: NodeJS.ProcessEnv; mark: string; output: number };

// run은 종료 코드를 돌려준다. signal이 끊기면 띄운 것을 모두 끝낸 뒤 signal.reason으로 실패한다.
export async function run({ file, args, cwd, env, mark, output }: Command, signal: AbortSignal, watchEvery = 2_000): Promise<number | null> {
  signal.throwIfAborted();
  const child = spawn(file, args, { cwd, env, detached: true, stdio: ['ignore', output, output] });
  const exited = once(child, 'exit') as Promise<[number | null, NodeJS.Signals | null]>;
  exited.catch(() => {});
  if (child.pid === undefined) {
    await exited; // 시작하지 못한 이유로 실패한다
    throw new Error('명령을 시작하지 못함');
  }
  const aborted = new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true }));

  const tree: Tree = { root: child.pid, mark: `${mark}=${env[mark]}`, seen: new Map() };
  let watching: Promise<unknown> = Promise.resolve();
  let watch: NodeJS.Timeout | undefined;
  try {
    await track(tree); // ps를 쓸 수 없으면 여기서 실패한다
    // 그룹을 떠나고 표식도 보이지 않는 프로세스는 부모가 끝나면 찾을 수 없으므로 도는 동안 기억해 둔다.
    watch = setInterval(() => (watching = track(tree).catch(() => {})), watchEvery);
    await Promise.race([exited, aborted]);
  } finally {
    clearInterval(watch);
    await watching;
    await killAll(tree);
  }
  signal.throwIfAborted();
  const [code] = await exited;
  return code;
}
