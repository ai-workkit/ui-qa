// 판정을 output.v1과 record.Run으로 만든다. 화면과 로그의 글은 넣지 않는다.
import { badOutput } from './errors.ts';
import { outputViolation, runViolation, type Attrs, type Output, type Run, type Task } from './contract.ts';
import type { QA, Result } from './qa.ts';

export type Outcome = { output: Output; run: Run };

export function outcome(task: Task, qa: QA, id: string, start: Date, end: Date): Outcome {
  const result = { output: buildOutput(task, qa), run: buildRun(task, qa, id, start, end) };
  const wrong = outputViolation(result.output);
  if (wrong) throw badOutput(`output.v1에 맞지 않음: ${wrong}`);
  const wrongRun = runViolation(result.run);
  if (wrongRun) throw badOutput(`실행 기록의 형식이 틀림: ${wrongRun}`);
  return result;
}

export function buildOutput(task: Task, qa: QA): Output {
  const pr = pullRequest(task);
  const origins = new Set(['external_worker', ...(task.input ? [task.input.body_origin] : [])]);
  return {
    task_id: task.task_id,
    bot_id: task.bot_id,
    bot_version: task.bot_version,
    ...(task.reply_to && { target: task.reply_to }),
    body: summary(qa),
    body_role: 'data',
    body_origins: [...origins].sort(),
    evidence_refs: pr ? [`pull_request:${pr.repository}#${pr.number}`] : [],
  };
}

function summary({ mode, results }: QA): string {
  const ids = (verdict: string) => results.filter((r) => r.verdict === verdict).map((r) => r.tc);
  const parts = [
    { tcs: ids('fail'), says: '실패했습니다' },
    { tcs: ids('undecidable'), says: '판정하지 못했습니다' },
    { tcs: ids('needs_check'), says: '사람이 확인해야 합니다' },
  ]
    .filter(({ tcs }) => tcs.length > 0)
    .map(({ tcs, says }) => `${tcs.length}건은 ${says}: ${tcs.join(', ')}`);
  const body = parts.length > 0 ? `TC ${results.length}건 중 ${parts.join('\n')}` : `TC ${results.length}건 통과`;
  return mode === 'seed' ? `${body}\n승인된 TC가 없어 seed 테스트만 실행했습니다` : body;
}

export function buildRun(task: Task, { results }: QA, id: string, start: Date, end: Date): Run {
  const pr = pullRequest(task);
  // 화면이 틀린 것은 봇의 실패가 아니다. 판정을 낸 실행은 success다.
  const judged = results.every((r) => r.verdict === 'pass' || r.verdict === 'fail');
  return {
    attrs: {
      'bot.id': task.bot_id,
      'bot.version': task.bot_version,
      'bot.trigger': task.trigger,
      'bot.data_scope': task.data_scope,
      'bot.task_key': task.task_id,
      'bot.execution_status': judged ? 'success' : 'undecidable',
      'bot.latency_ms': end.getTime() - start.getTime(),
      'bot.output_ref': `out/${id}`,
      'bot.uiqa.run_id': id,
      ...(pr && { 'bot.repository': pr.repository, 'bot.pr_number': pr.number }),
    },
    start: start.toISOString(),
    end: end.toISOString(),
    steps: results.map((r) => step(r, id, start, end)),
  };
}

function step(r: Result, id: string, start: Date, end: Date) {
  const inside = (at: number) => new Date(Math.min(Math.max(at, start.getTime()), end.getTime()));
  const from = Date.parse(r.started_at);
  const attrs: Attrs = {
    'bot.uiqa.tc_id': r.tc,
    'bot.uiqa.attempt': r.attempt,
    'bot.uiqa.verdict': r.verdict,
    'bot.latency_ms': r.duration_ms,
    'bot.output_ref': `out/${id}/${r.tc}`,
  };
  if (r.reasons[0]) attrs['bot.uiqa.reason'] = r.reasons[0].code;
  return { name: r.tc, start: inside(from).toISOString(), end: inside(from + r.duration_ms).toISOString(), attrs };
}

// pullRequest는 PR 이벤트의 저장소와 번호다. 본문은 외부 글이라 형식이 맞는 값만 쓴다.
function pullRequest({ input }: Task): { repository: string; number: number } | undefined {
  if (input?.body_origin !== 'github_webhook') return undefined;
  const body = input.body as { pull_request?: { number?: unknown }; repository?: { full_name?: unknown } } | undefined;
  const number = body?.pull_request?.number;
  const repository = body?.repository?.full_name;
  if (typeof number !== 'number' || !Number.isSafeInteger(number) || number < 1) return undefined;
  if (typeof repository !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9_-]{0,38}\/[A-Za-z0-9._-]{1,100}$/.test(repository)) return undefined;
  return { repository, number };
}
