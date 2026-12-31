// Temporal 페이로드 암호화. 형식은 bot-runtime의 docs/design/tasks/rt-codec.md를 따른다.
import { readFileSync } from 'node:fs';
import { webcrypto } from 'node:crypto';
import { METADATA_ENCODING_KEY, type Payload, type PayloadCodec } from '@temporalio/common';
import proto from '@temporalio/proto';

const { Payload: PayloadMessage } = proto.temporal.api.common.v1;
const ENCODING = 'binary/aes256gcm-v1';
const KEY_ID = 'encryption-key-id';
const NONCE_BYTES = 12;
const TAG_BYTES = 16;
const text = new TextEncoder();
const utf8 = (b?: Uint8Array | null) => new TextDecoder().decode(b ?? new Uint8Array());

export class CodecError extends Error {
  readonly code: 'not_encrypted' | 'unknown_key' | 'authentication';
  constructor(code: CodecError['code'], detail = '') {
    super(`페이로드를 읽지 못함: ${code}${detail}`);
    this.code = code;
  }
}

// KeyringError의 문구에는 키 값을 넣지 않는다.
export class KeyringError extends Error {}

export class PayloadCipher implements PayloadCodec {
  readonly #write: string;
  readonly #keys: Map<string, webcrypto.CryptoKey>;

  private constructor(write: string, keys: Map<string, webcrypto.CryptoKey>) {
    this.#write = write;
    this.#keys = keys;
  }

  static load(path: string): Promise<PayloadCipher> {
    return PayloadCipher.parse(readFileSync(path));
  }

  static async parse(data: Uint8Array): Promise<PayloadCipher> {
    const ring = parseKeyring(data);
    const keys = new Map<string, webcrypto.CryptoKey>();
    for (const [id, raw] of ring.keys) {
      keys.set(id, await webcrypto.subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']));
    }
    return new PayloadCipher(ring.write, keys);
  }

  async encode(payloads: Payload[]): Promise<Payload[]> {
    return Promise.all(
      payloads.map(async (payload) => {
        const nonce = webcrypto.getRandomValues(new Uint8Array(NONCE_BYTES));
        const plain = new Uint8Array(PayloadMessage.encode(payload).finish());
        const sealed = await webcrypto.subtle.encrypt(params(this.#write, nonce), this.#key(this.#write), plain);
        return {
          metadata: { [METADATA_ENCODING_KEY]: text.encode(ENCODING), [KEY_ID]: text.encode(this.#write) },
          data: Buffer.concat([nonce, new Uint8Array(sealed)]),
        };
      }),
    );
  }

  async decode(payloads: Payload[]): Promise<Payload[]> {
    return Promise.all(
      payloads.map(async (payload) => {
        if (utf8(payload.metadata?.[METADATA_ENCODING_KEY]) !== ENCODING) throw new CodecError('not_encrypted');
        const id = utf8(payload.metadata?.[KEY_ID]);
        const key = this.#key(id);
        const data = new Uint8Array(payload.data ?? []);
        if (data.length < NONCE_BYTES + TAG_BYTES) throw new CodecError('authentication');
        const plain = await webcrypto.subtle
          .decrypt(params(id, data.subarray(0, NONCE_BYTES)), key, data.subarray(NONCE_BYTES))
          .catch(() => {
            throw new CodecError('authentication');
          });
        return PayloadMessage.decode(new Uint8Array(plain));
      }),
    );
  }

  #key(id: string): webcrypto.CryptoKey {
    const key = this.#keys.get(id);
    if (!key) throw new CodecError('unknown_key', ` ${JSON.stringify(id.slice(0, 64))}`);
    return key;
  }
}

function params(id: string, iv: Uint8Array<ArrayBuffer>): webcrypto.AeadParams {
  return { name: 'AES-GCM', iv, tagLength: TAG_BYTES * 8, additionalData: text.encode(`ai-workkit/temporal-payload/v1\0${id}`) };
}

function parseKeyring(data: Uint8Array): { write: string; keys: [string, Uint8Array<ArrayBuffer>][] } {
  let source: string;
  let ring: unknown;
  try {
    source = new TextDecoder('utf-8', { fatal: true }).decode(data);
    ring = JSON.parse(source);
  } catch {
    throw new KeyringError('키 파일이 JSON이 아님'); // 원래 문구에는 파일의 일부가 들어간다
  }
  if (!isObject(ring) || Object.keys(ring).sort().join() !== 'keys,write' || !isObject(ring.keys)) {
    throw new KeyringError('키 파일의 필드는 write와 keys 둘이어야 함');
  }
  const entries = Object.entries(ring.keys);
  // JSON.parse는 중복 키를 조용히 덮는다. 원문의 필드 수가 읽은 수와 같은지 본다.
  const fields = [...source.matchAll(/"(?:[^"\\]|\\.)*"(\s*:)?/g)].filter((m) => m[1] !== undefined).length;
  if (fields !== entries.length + 2) throw new KeyringError('키 파일에 같은 필드가 두 번 나옴');
  if (entries.length === 0) throw new KeyringError('키가 없음');
  if (typeof ring.write !== 'string' || !Object.hasOwn(ring.keys, ring.write)) throw new KeyringError('write가 keys에 없음');

  const seen = new Set<string>();
  const keys = entries.map(([id, value], i): [string, Uint8Array<ArrayBuffer>] => {
    if (!/^[a-z0-9][a-z0-9._-]{0,63}$/.test(id)) throw new KeyringError(`${i + 1}번째 키의 id 형식이 틀림`);
    const raw = typeof value === 'string' ? Buffer.from(value, 'base64') : Buffer.alloc(0);
    if (raw.length !== 32 || raw.toString('base64') !== value) throw new KeyringError(`${i + 1}번째 키가 base64로 적은 32바이트가 아님`);
    if (seen.has(value)) throw new KeyringError(`${i + 1}번째 키가 앞의 키와 같음`);
    seen.add(value);
    return [id, new Uint8Array(raw)];
  });
  return { write: ring.write, keys };
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}
