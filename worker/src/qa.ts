// uiqa 명령으로 화면 QA를 한 번 실행하고 판정을 읽는다.
import { createHash } from 'node:crypto';
import { closeSync, mkdirSync, openSync, readFileSync, writeFileSync } from 'node:fs';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { failed } from './errors.ts';
import { run } from './process.ts';

export type Verdict = 'pass' | 'fail' | 'undecidable' | 'needs_check';

// judge.Result에서 쓰는 필드만 적는다. title, detail, log_lines에는 화면 문구가 들어간다.
export type Result = {
  tc: string;
  attempt: number;
  verdict: Verdict;
  reasons: { code: string }[];
  started_at: string;
  duration_ms: number;
};

export type QA = { mode: string; results: Result[] };

// Attempt는 활동 시도 하나를 가리킨다. 자리를 잃고 다시 부른 활동은 시도 번호가 다시 1이라 활동 id까지 넣는다.
export type Attempt = { taskId: string; workflowRunId: string; activityId: string; attempt: number };

// runID는 증거 폴더 이름이다. 앞부분이 같으면 같은 작업이다. uiqa의 실행 id 형식(40자)에 맞춘다.
export function runID(a: Attempt): string {
  const hash = (s: string, n: number) => createHash('sha256').update(s).digest('hex').slice(0, n);
  return `${hash(a.taskId, 16)}-${hash(`${a.workflowRunId}\n${a.activityId}`, 10)}-${a.attempt}`;
}

// 웹 페이지를 여는 프로세스에 코덱 키의 경로나 DB 접속 정보를 넘기지 않는다.
const passed = ['PATH', 'HOME', 'LANG', 'LC_ALL', 'TZ', 'PLAYWRIGHT_BROWSERS_PATH'];

export type Paths = { root: string; uiqa: string; demo: string };

export async function runQA(paths: Paths, attempt: Attempt, port: number, signal: AbortSignal): Promise<QA> {
  const id = runID(attempt);
  const dir = join(paths.root, 'out', id);
  mkdirSync(join(paths.root, 'out'), { recursive: true });
  mkdirSync(dir); // 이미 있으면 실패한다. 다른 시도의 증거에 섞지 않는다
  mkdirSync(join(dir, '_raw'));
  writeFileSync(join(dir, 'task.json'), `${JSON.stringify(attempt, null, 2)}\n`);

  const tmp = await mkdtemp(join(tmpdir(), `uiqa-${id}-`));
  const output = openSync(join(dir, '_raw', 'command.log'), 'a');
  try {
    const env: NodeJS.ProcessEnv = { TMPDIR: tmp, UIQA_PORT: String(port), UIQA_DEMO_BIN: paths.demo };
    for (const name of passed) if (process.env[name] !== undefined) env[name] = process.env[name];
    const uiqa = async (name: string, args: string[], ok: number[]) => {
      const code = await run({ file: paths.uiqa, args: [name, '--run', id, ...args], cwd: paths.root, env, mark: 'TMPDIR', output }, signal);
      if (code === null || !ok.includes(code)) throw failed(`uiqa ${name}의 종료 코드 ${code}. 출력은 out/${id}/_raw/command.log`);
      return code;
    };

    // 1은 실패한 테스트가 있다는 뜻이다. 판정은 judge가 한다.
    if ((await uiqa('run', ['--seed-when-empty'], [0, 1])) === 1 && browserMissing(readJSON(join(dir, '_raw', 'report.json')))) {
      throw failed('브라우저가 시작하지 않음');
    }
    await uiqa('judge', [], [0, 1, 3]);
    const judged = readJSON(join(dir, 'results.json')) as { run_id: string; results: Result[] };
    if (judged.run_id !== id || judged.results.length === 0) throw failed('판정한 TC가 없음');
    await uiqa('evidence', [], [0]);
    const { mode } = readJSON(join(dir, 'selection.json')) as { mode: string };
    return { mode, results: judged.results };
  } finally {
    closeSync(output);
    await rm(tmp, { recursive: true, force: true });
  }
}

function readJSON(path: string): unknown {
  return JSON.parse(readFileSync(path, 'utf8'));
}

type Suite = { suites?: Suite[]; specs?: { tests: { results: { errors?: { message?: string }[] }[] }[] }[] };

// browserMissing은 모든 테스트가 브라우저를 띄우지 못해 실패했는지 본다. 화면의 실패로 세지 않는다.
export function browserMissing(report: unknown): boolean {
  const results = (s: Suite): { errors?: { message?: string }[] }[] => [
    ...(s.suites ?? []).flatMap(results),
    ...(s.specs ?? []).flatMap((spec) => spec.tests.flatMap((t) => t.results)),
  ];
  const all = results(report as Suite);
  return all.length > 0 && all.every((r) => r.errors?.some((e) => e.message?.includes('browserType.launch')));
}
