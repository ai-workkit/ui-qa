// contract/의 골든 벡터를 읽는다.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { Payload } from '@temporalio/common';
import { PayloadCipher } from '../src/codec.ts';
import { contractDir, type Task } from '../src/contract.ts';

export const readJSON = (path: string) => JSON.parse(readFileSync(join(contractDir, path), 'utf8'));
export const external = (name: string) => readJSON(join('testdata', 'external', name));
export const codecVectors = readJSON('testdata/codec/vectors.json');
export const cipher = () => PayloadCipher.parse(Buffer.from(JSON.stringify(codecVectors.keyring)));

type PayloadJSON = { metadata?: Record<string, string>; data?: string };
export const payload = (p: PayloadJSON): Payload => ({
  metadata: Object.fromEntries(Object.entries(p.metadata ?? {}).map(([k, v]) => [k, Buffer.from(v, 'base64')])),
  data: Buffer.from(p.data ?? '', 'base64'),
});

// task는 지금부터 left초가 남은 예약 작업이다.
export const task = (change: Record<string, unknown> = {}, left = 3600): Task => ({
  ...external('schedule.task.json'),
  deadline: new Date(Date.now() + left * 1000).toISOString(),
  ...change,
});

type Operation = { op: 'add' | 'remove'; path: string; value?: unknown };
// apply는 RFC 6902의 add와 remove다. 경로는 객체 필드만 가리킨다.
export function apply(doc: unknown, patch: Operation[]): any {
  const copy = structuredClone(doc) as any;
  for (const { op, path, value } of patch) {
    const tokens = path.split('/').slice(1);
    const last = tokens.pop()!;
    const parent = tokens.reduce((at, token) => at[token], copy);
    if (op === 'add') parent[last] = value;
    else if (op === 'remove' && Object.hasOwn(parent, last)) delete parent[last];
    else throw new Error(`적용할 수 없는 연산: ${op} ${path}`);
  }
  return copy;
}
