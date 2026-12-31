import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { ConfigError, readConfig } from '../src/config.ts';

const root = mkdtempSync(join(tmpdir(), 'uiqa-test-'));
after(() => rmSync(root, { recursive: true, force: true }));
mkdirSync(join(root, 'bin'));
for (const name of ['uiqa', 'demo']) {
  writeFileSync(join(root, 'bin', name), '');
  chmodSync(join(root, 'bin', name), 0o755);
}
const file = (name: string, text: string) => (writeFileSync(join(root, name), text), join(root, name));
const env = {
  TEMPORAL_ADDRESS: '127.0.0.1:1', TEMPORAL_NAMESPACE: 'bot-runtime', TEMPORAL_CODEC_KEYRING_FILE: file('ring', '{}'),
  WORKER_BUILD_ID: 'abc', UIQA_WORKER_PORTS: '21801,21802', PGHOST: '127.0.0.1', PGPORT: '5432', PGUSER: 'u', PGDATABASE: 'd',
  PGSSLMODE: 'disable', WORKER_DATABASE_PASSWORD_FILE: file('password', 'secret\n'),
};
const tls = {
  TEMPORAL_TLS_SERVER_CA_CERT_PATH: file('ca', 'CA'), TEMPORAL_TLS_CLIENT_CERT_PATH: file('crt', 'CRT'),
  TEMPORAL_TLS_CLIENT_KEY_PATH: file('key', 'KEY'), TEMPORAL_TLS_SERVER_NAME: 'temporal-frontend',
};

test('값을 읽는다', () => {
  const c = readConfig(env, root);
  assert.deepEqual([c.ports, c.db.password, c.db.ssl, c.tls, c.metricsAddress], [[21801, 21802], 'secret', false, undefined, undefined]);
  const secure = readConfig({ ...env, ...tls, PGSSLMODE: 'verify-full', PGSSLROOTCERT: file('pgca', 'PGCA') }, root);
  assert.deepEqual(secure.db.ssl, { rejectUnauthorized: true, ca: Buffer.from('PGCA') });
  assert.equal(secure.tls?.serverNameOverride, 'temporal-frontend');
  assert.deepEqual(secure.tls?.clientCertPair, { crt: Buffer.from('CRT'), key: Buffer.from('KEY') });
});

for (const name of Object.keys(env)) {
  test(`필수: ${name}`, () => {
    assert.throws(() => readConfig({ ...env, [name]: '' }, root), (err: Error) => err instanceof ConfigError && err.message.includes(name));
  });
}
for (const [name, change] of [
  ['GitHub 토큰', { GH_TOKEN: 'secret' }],
  ['모델 키', { ANTHROPIC_API_KEY: 'secret' }],
  ['환경 변수의 DB 비밀번호', { PGPASSWORD: 'secret' }],
  ['포트 하나', { UIQA_WORKER_PORTS: '21801' }],
  ['같은 포트', { UIQA_WORKER_PORTS: '21801,21801' }],
  ['포트가 아닌 값', { UIQA_WORKER_PORTS: '21801,80@secret' }],
  ['범위 밖 포트', { UIQA_WORKER_PORTS: '21801,70000' }],
  ['서버를 확인하지 않는 DB 접속', { PGSSLMODE: 'require' }],
  ['TLS 일부', { ...tls, TEMPORAL_TLS_CLIENT_KEY_PATH: '' }],
  ['TLS 파일 없음', { ...tls, TEMPORAL_TLS_CLIENT_KEY_PATH: '/없음/secret' }],
  ['비밀번호 파일 없음', { WORKER_DATABASE_PASSWORD_FILE: '/없음/secret' }],
] as const) {
  test(`거부: ${name}`, () => {
    assert.throws(() => readConfig({ ...env, ...change }, root), (err: Error) => err instanceof ConfigError && !err.message.includes('secret'));
  });
}

test('명령을 빌드하지 않았으면 거부한다', () => {
  assert.throws(() => readConfig(env, join(root, '없음')), /go build/);
});

test('설정이 틀리면 종료 코드 2로 끝난다', () => {
  const main = fileURLToPath(new URL('../src/main.ts', import.meta.url));
  const got = spawnSync(process.execPath, [main], { env: { PATH: process.env.PATH }, encoding: 'utf8' });
  assert.equal(got.status, 2, got.stderr);
  assert.match(got.stderr, /환경 변수가 없음: TEMPORAL_ADDRESS/);
});
