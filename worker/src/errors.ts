import { ApplicationFailure } from '@temporalio/common';

// 문구는 워커 로그에 평문으로 남는다(rt-uiqa.md 「오류」). 이벤트 본문, 화면 문구, 다른 오류의 문구를 넣지 않는다.
export const badTask = (message: string) => ApplicationFailure.nonRetryable(message, 'external_task');
export const timedOut = (message: string) => ApplicationFailure.nonRetryable(message, 'external_timeout');
export const badOutput = (message: string) => ApplicationFailure.nonRetryable(message, 'external_output');
export const failed = (message: string) => ApplicationFailure.retryable(message, 'external_error');
export const slotLost = () => ApplicationFailure.nonRetryable('실행 자리의 임대가 끝남', 'slot_lost');

// errorCode는 로그에 남겨도 되는 값이다. 오류의 문구에는 경로나 접속 정보가 들어갈 수 있다.
export function errorCode(err: unknown): string {
  const { code, name } = (err ?? {}) as { code?: unknown; name?: unknown };
  return typeof code === 'string' ? code : typeof name === 'string' ? name : 'unknown';
}
