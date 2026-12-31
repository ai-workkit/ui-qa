// external.run 활동. 계약은 bot-runtime의 docs/design/tasks/rt-uiqa.md다.
import { Context } from '@temporalio/activity';
import { ApplicationFailure, CancelledFailure } from '@temporalio/common';
import { badTask, errorCode, failed, timedOut } from './errors.ts';
import { taskViolation, type Task } from './contract.ts';
import { runID, type Attempt, type QA } from './qa.ts';
import { outcome, type Outcome } from './result.ts';
import { hold, type Renew } from './slot.ts';

export const QUEUE = 'external-ui-qa';
export const ACTIVITY = 'external.run';
export const BOT_ID = 'ui-qa';
// 정의의 budget.max_concurrency
export const MAX_CONCURRENCY = 2;

export type Deps = {
  renew: Renew;
  qa: (attempt: Attempt, port: number, signal: AbortSignal) => Promise<QA>;
  ports: number[]; // 동시에 도는 활동마다 하나
  every?: number;
  grace?: number;
};

export type Call = Omit<Attempt, 'taskId'> & {
  signal: AbortSignal;
  heartbeat: () => void;
  log: { info(message: string, attrs?: Record<string, unknown>): void; warn(message: string, attrs?: Record<string, unknown>): void };
};

export function checkTask(doc: unknown): Task {
  const wrong = taskViolation(doc);
  if (wrong) throw badTask(`task.v1에 맞지 않음: ${wrong}`);
  const task = doc as Task;
  if (task.bot_id !== BOT_ID) throw badTask('다른 봇의 작업');
  if (task.input?.body_ref !== undefined) throw badTask('body_ref로 넘긴 본문은 아직 읽을 수 없음');
  return task;
}

export async function execute(deps: Deps, call: Call, holder: unknown, doc: unknown): Promise<Outcome> {
  const task = checkTask(doc);
  // 워커에 든 코드만 실행한다. PR에서 온 작업에 답하면 그 PR의 코드를 검사한 것으로 읽힌다.
  if (task.event_ref.source === 'github') throw badTask('GitHub 이벤트의 코드는 받아 실행할 수 없음');
  if (typeof holder !== 'string' || holder === '') throw badTask('holder가 비었음');
  const left = Date.parse(task.deadline) - Date.now();
  if (left <= 0) throw timedOut('작업의 deadline이 지남');
  const budget = task.budget.timeout_seconds * 1000;
  const limit = new AbortController();
  const timer = setTimeout(
    () => limit.abort(timedOut(left < budget ? '작업의 deadline이 지남' : `실행 시간이 ${task.budget.timeout_seconds}초를 넘음`)),
    Math.min(left, budget),
  );

  const attempt = { taskId: task.task_id, workflowRunId: call.workflowRunId, activityId: call.activityId, attempt: call.attempt };
  const id = runID(attempt);
  const port = deps.ports.shift();
  try {
    if (port === undefined) throw failed('빈 포트가 없음');
    return await hold(
      {
        renew: deps.renew,
        heartbeat: call.heartbeat,
        signal: AbortSignal.any([call.signal, limit.signal]),
        onRenewError: (err) => call.log.warn('임대를 갱신하지 못함', { code: errorCode(err) }),
        every: deps.every,
        grace: deps.grace,
      },
      holder,
      async (signal) => {
        const start = new Date();
        call.log.info('화면 QA 시작', { uiqaRunId: id });
        const qa = await deps.qa(attempt, port, signal);
        return outcome(task, qa, id, start, new Date());
      },
    );
  } catch (err) {
    throw publicError(err, call, id);
  } finally {
    clearTimeout(timer);
    if (port !== undefined) deps.ports.push(port);
  }
}

// publicError는 Temporal과 로그에 남길 오류만 내보낸다. 모르는 오류의 문구는 버리고 코드만 로그에 적는다.
function publicError(err: unknown, call: Call, id: string): Error {
  if (err instanceof CancelledFailure) {
    // 배포로 멈춘 활동은 취소된 것이 아니다. 다른 워커가 다시 해야 한다.
    return err.message === 'WORKER_SHUTDOWN' ? failed('워커가 멈춤') : err;
  }
  if (err instanceof ApplicationFailure) return err;
  call.log.warn('화면 QA를 실행하지 못함', { uiqaRunId: id, code: errorCode(err) });
  return failed('화면 QA를 실행하지 못함');
}

export function activities(deps: Deps) {
  return {
    [ACTIVITY]: async (holder: unknown, task: unknown): Promise<Outcome> => {
      const ctx = Context.current();
      const { activityId, attempt, workflowExecution } = ctx.info;
      return execute(
        deps,
        {
          workflowRunId: workflowExecution?.runId ?? '',
          activityId,
          attempt,
          signal: ctx.cancellationSignal,
          heartbeat: () => ctx.heartbeat(),
          log: ctx.log,
        },
        holder,
        task,
      );
    },
  };
}
