// 작업, 출력, 실행 기록의 검사. 스키마 둘은 contract/의 고정된 사본이다.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { Ajv2020, type ValidateFunction } from 'ajv/dist/2020.js';

export type Target = { kind: string; [field: string]: unknown };

export type Task = {
  task_id: string;
  bot_id: string;
  bot_version: string;
  event_ref: { source: string };
  trigger: string;
  data_scope: string;
  deadline: string;
  budget: { max_tokens: number; timeout_seconds: number };
  input?: { body_origin: string; body?: Record<string, unknown>; body_ref?: unknown };
  reply_to?: Target;
};

export type Output = {
  task_id: string;
  bot_id: string;
  bot_version: string;
  target?: Target;
  body: string;
  body_role: 'data';
  body_origins: string[];
  evidence_refs: string[];
};

export type Attrs = Record<string, string | number | boolean>;
export type Step = { name: string; start: string; end: string; attrs: Attrs };
export type Run = { attrs: Attrs; start: string; end: string; steps: Step[] };

export const contractDir = join(import.meta.dirname, '..', 'contract');
const readSchema = (name: string) => JSON.parse(readFileSync(join(contractDir, 'schema', name), 'utf8'));

// 스키마는 if·then 안에서 type을 생략한다. strictTypes는 이를 로그로만 알리므로 끈다.
const ajv = new Ajv2020({ strictTypes: false });
const taskV1 = ajv.compile<Task>(readSchema('task.v1.json'));
const outputV1 = ajv.compile<Output>(readSchema('output.v1.json'));

// violation은 어긋난 자리와 규칙만 돌려준다. Ajv의 문구에는 값이 들어갈 수 있다.
function violation(validate: ValidateFunction, doc: unknown): string {
  if (validate(doc)) return '';
  const { instancePath = '', keyword = '' } = validate.errors?.[0] ?? {};
  return `${instancePath || '/'} ${keyword}`;
}

export const taskViolation = (doc: unknown) => violation(taskV1, doc);
export const outputViolation = (doc: unknown) => violation(outputV1, doc);

// bot-record에는 record.Run의 JSON Schema가 없다. 이 워커가 쓰는 속성만 받으므로 record.Run.Validate보다 좁다.
// 모델을 부르지 않아 gen_ai.*는 받지 않는다. 판정은 vectors.json의 runs로 확인한다.
const text = { type: 'string', minLength: 1 };
const count = { type: 'integer', minimum: 0 };
const time = { type: 'string', pattern: '^\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(\\.\\d+)?(Z|[+-]\\d{2}:\\d{2})$' };
const attrs = {
  type: 'object',
  propertyNames: { pattern: '^bot\\.' },
  additionalProperties: { type: ['string', 'number', 'boolean'] },
  properties: {
    'bot.id': text,
    'bot.version': text,
    'bot.task_key': text,
    'bot.trigger': { enum: ['human', 'schedule', 'interject', 'bot'] },
    'bot.execution_status': { enum: ['success', 'failure', 'timeout', 'undecidable'] },
    'bot.data_scope': { enum: ['internal', 'customer'] },
    'bot.repository': text,
    'bot.pr_number': count,
    'bot.latency_ms': count,
    'bot.cost_usd': { type: 'number', minimum: 0 },
    'bot.output_ref': text,
  },
};
const runShape = ajv.compile<Run>({
  type: 'object',
  required: ['attrs', 'start', 'end'],
  additionalProperties: false,
  properties: {
    attrs: {
      ...attrs,
      required: ['bot.id', 'bot.version', 'bot.trigger', 'bot.task_key', 'bot.execution_status', 'bot.data_scope'],
    },
    start: time,
    end: time,
    steps: {
      type: 'array',
      items: {
        type: 'object',
        required: ['name', 'start', 'end'],
        additionalProperties: false,
        properties: { name: text, start: time, end: time, attrs },
      },
    },
  },
});

export function runViolation(doc: unknown): string {
  const shape = violation(runShape, doc);
  if (shape) return shape;
  const run = doc as Omit<Run, 'steps'> & { steps?: Step[] };
  const [start, end] = [Date.parse(run.start), Date.parse(run.end)];
  if (!(start <= end)) return '/end 시각';
  const outside = (run.steps ?? []).findIndex((s) => {
    const [from, to] = [Date.parse(s.start), Date.parse(s.end)];
    return !(start <= from && from <= to && to <= end);
  });
  return outside < 0 ? '' : `/steps/${outside} 시각`;
}
