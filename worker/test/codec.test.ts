import assert from 'node:assert/strict';
import { test } from 'node:test';
import proto from '@temporalio/proto';
import { KeyringError, PayloadCipher } from '../src/codec.ts';
import { cipher, codecVectors, payload } from './golden.ts';

const { Payload: Message } = proto.temporal.api.common.v1;
const plain = (p: any) => ({
  metadata: Object.fromEntries(Object.entries(p.metadata ?? {}).map(([k, v]) => [k, Buffer.from(v as Uint8Array).toString('base64')])),
  data: Buffer.from(p.data ?? []).toString('base64'),
});

assert.ok(codecVectors.decode.length > 0 && codecVectors.reject.length > 0);
for (const v of codecVectors.decode) {
  test(`읽기: ${v.name}`, async () => {
    const [got] = await (await cipher()).decode([payload(v.payload)]);
    assert.deepEqual(plain(got), plain(Message.decode(Buffer.from(v.plaintext, 'base64'))));
  });
}
for (const v of codecVectors.reject) {
  test(`거부: ${v.name}`, async () => {
    await assert.rejects((await cipher()).decode([payload(v.payload)]), { code: v.error });
  });
}

test('쓴 값을 다시 읽고 nonce는 매번 다르다', async () => {
  const c = await cipher();
  const given = { metadata: { encoding: Buffer.from('json/plain') }, data: Buffer.from('"화면 문구"') };
  const sealed = await c.encode(Array.from({ length: 2000 }, () => given));
  assert.equal(new Set(sealed.map((p) => Buffer.from(p.data!.subarray(0, 12)).toString('hex'))).size, 2000);
  assert.ok(!Buffer.from(sealed[0]!.data!).includes('화면'));
  assert.deepEqual(plain((await c.decode([sealed[0]!]))[0]), plain(given));
});

const [a, b] = Object.values(codecVectors.keyring.keys) as [string, string];
for (const [name, source] of [
  ['JSON이 아님', `{"write": "k1", "keys": {"k1": "${a}"`],
  ['UTF-8이 아님', Buffer.concat([Buffer.from('{"write": "k1", "keys": {"k1": "'), Buffer.from([0xff]), Buffer.from('"}}')])],
  ['배열', '[]'],
  ['모르는 필드', `{"write": "k1", "keys": {"k1": "${a}"}, "read": 1}`],
  ['keys가 없음', '{"write": "k1"}'],
  ['keys가 빔', '{"write": "k1", "keys": {}}'],
  ['write가 keys에 없음', `{"write": "k2", "keys": {"k1": "${a}"}}`],
  ['중복된 write', `{"write": "k1", "write": "k1", "keys": {"k1": "${a}"}}`],
  ['중복된 키 id', `{"write": "k1", "keys": {"k1": "${b}", "k1": "${a}"}}`],
  ['이스케이프로 적은 중복 키 id', `{"write": "k1", "keys": {"k1": "${b}", "\\u006b1": "${a}"}}`],
  ['같은 키 둘', `{"write": "k1", "keys": {"k1": "${a}", "k2": "${a}"}}`],
  ['키 id 형식', `{"write": "K1", "keys": {"K1": "${a}"}}`],
  ['31바이트', `{"write": "k1", "keys": {"k1": "${Buffer.alloc(31, 1).toString('base64')}"}}`],
  ['공백이 섞인 base64', `{"write": "k1", "keys": {"k1": " ${a}"}}`],
  ['문자열이 아닌 키', '{"write": "k1", "keys": {"k1": 1}}'],
] as const) {
  test(`키 파일 거부: ${name}`, async () => {
    await assert.rejects(PayloadCipher.parse(Buffer.from(source as string)), (err: Error) => {
      assert.ok(err instanceof KeyringError, String(err));
      for (const secret of [a, b]) assert.ok(!err.message.includes(secret.slice(0, 8)), '문구에 키가 들어감');
      return true;
    });
  });
}
