// 확인용 워크플로. 활동 옵션과 slot_lost 처리는 bot-runtime의 rt-uiqa.md 「호출」과 같다.
import { ActivityCancellationType, ActivityFailure, ApplicationFailure, proxyActivities } from '@temporalio/workflow';
import type { Task } from '../src/contract.ts';
import type { Outcome } from '../src/result.ts';

export async function callExternal(holders: string[], task: Task): Promise<Outcome> {
  const { 'external.run': externalRun } = proxyActivities<{ 'external.run': (holder: string, task: Task) => Promise<Outcome> }>({
    startToCloseTimeout: (task.budget.timeout_seconds + 60) * 1000,
    heartbeatTimeout: '30s',
    retry: { maximumAttempts: 3, maximumInterval: '30s' },
    cancellationType: ActivityCancellationType.WAIT_CANCELLATION_COMPLETED,
  });
  for (const holder of holders) {
    try {
      return await externalRun(holder, task);
    } catch (err) {
      const lost = err instanceof ActivityFailure && err.cause instanceof ApplicationFailure && err.cause.type === 'slot_lost';
      if (!lost) throw err;
    }
  }
  throw ApplicationFailure.nonRetryable('자리를 모두 잃음', 'slot_lost');
}
