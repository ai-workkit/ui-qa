import { DefaultFailureConverter } from '@temporalio/common';

// SDK가 이 파일을 경로로 읽는다. 끄면 오류 문구와 스택이 Temporal에 평문으로 저장된다.
export const failureConverter = new DefaultFailureConverter({ encodeCommonAttributes: true });
