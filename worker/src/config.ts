// 환경 변수를 읽는다. 이름은 bot-runtime의 워커와 같다.
import { accessSync, constants, readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { PoolConfig } from 'pg';
import type { Paths } from './qa.ts';
import { MAX_CONCURRENCY } from './activity.ts';

export type Config = {
  address: string;
  namespace: string;
  tls: TLS | undefined;
  keyringFile: string;
  buildId: string;
  metricsAddress: string | undefined;
  ports: number[];
  db: PoolConfig;
  paths: Paths;
};

type TLS = {
  serverNameOverride: string;
  serverRootCACertificate: Buffer;
  clientCertPair: { crt: Buffer; key: Buffer };
};

// ConfigError의 문구는 표준 오류에 그대로 쓴다. 값을 넣지 않는다.
export class ConfigError extends Error {}

const required = [
  'TEMPORAL_ADDRESS', 'TEMPORAL_NAMESPACE', 'TEMPORAL_CODEC_KEYRING_FILE', 'WORKER_BUILD_ID', 'UIQA_WORKER_PORTS',
  'PGHOST', 'PGPORT', 'PGUSER', 'PGDATABASE', 'PGSSLMODE', 'WORKER_DATABASE_PASSWORD_FILE',
];
const tlsNames = ['TEMPORAL_TLS_SERVER_CA_CERT_PATH', 'TEMPORAL_TLS_CLIENT_CERT_PATH', 'TEMPORAL_TLS_CLIENT_KEY_PATH', 'TEMPORAL_TLS_SERVER_NAME'];
// 웹 페이지를 여는 프로세스라 토큰을 갖지 않는다. 있으면 배포가 비밀값을 잘못 붙인 것이다.
const forbidden = ['GH_TOKEN', 'GITHUB_TOKEN', 'ANTHROPIC_API_KEY', 'WORKER_ANTHROPIC_KEY_FILE', 'PGPASSWORD'];

export function readConfig(env: NodeJS.ProcessEnv, root: string): Config {
  const missing = required.filter((name) => !env[name]);
  if (missing.length > 0) throw new ConfigError(`환경 변수가 없음: ${missing.join(', ')}`);
  const extra = forbidden.filter((name) => env[name]);
  if (extra.length > 0) throw new ConfigError(`이 워커가 갖지 않는 값이 있음: ${extra.join(', ')}`);
  const get = (name: string) => env[name]!;

  const ports = get('UIQA_WORKER_PORTS').split(',').map((p) => (/^[0-9]{1,5}$/.test(p) ? Number(p) : 0));
  if (ports.length !== MAX_CONCURRENCY || new Set(ports).size !== ports.length || ports.some((p) => p < 1 || p > 65535)) {
    throw new ConfigError(`UIQA_WORKER_PORTS는 쉼표로 나눈 서로 다른 포트 ${MAX_CONCURRENCY}개여야 함`);
  }
  const paths = { root, uiqa: join(root, 'bin', 'uiqa'), demo: join(root, 'bin', 'demo') };
  for (const name of ['uiqa', 'demo']) {
    try {
      accessSync(join(root, 'bin', name), constants.X_OK);
    } catch {
      throw new ConfigError(`bin/${name}이 없음. go build -o bin/ ./cmd/uiqa ./cmd/demo`);
    }
  }
  return {
    address: get('TEMPORAL_ADDRESS'),
    namespace: get('TEMPORAL_NAMESPACE'),
    tls: readTLS(env),
    keyringFile: get('TEMPORAL_CODEC_KEYRING_FILE'),
    buildId: get('WORKER_BUILD_ID'),
    metricsAddress: env.WORKER_METRICS_ADDRESS || undefined,
    ports,
    db: {
      host: get('PGHOST'),
      port: Number(get('PGPORT')),
      user: get('PGUSER'),
      database: get('PGDATABASE'),
      password: read(env, 'WORKER_DATABASE_PASSWORD_FILE').toString('utf8').trim(),
      ssl: databaseTLS(env),
    },
    paths,
  };
}

function read(env: NodeJS.ProcessEnv, name: string): Buffer {
  try {
    return readFileSync(env[name]!);
  } catch {
    throw new ConfigError(`${name}의 파일을 읽지 못함`);
  }
}

// 넷을 모두 주면 mTLS, 모두 비우면 평문이다. 일부만 있으면 평문으로 접속하지 않고 멈춘다.
function readTLS(env: NodeJS.ProcessEnv): TLS | undefined {
  const given = tlsNames.filter((name) => env[name]);
  if (given.length === 0) return undefined;
  if (given.length < tlsNames.length) {
    throw new ConfigError(`TEMPORAL_TLS_* 넷 중 빠진 값: ${tlsNames.filter((name) => !env[name]).join(', ')}`);
  }
  return {
    serverNameOverride: env.TEMPORAL_TLS_SERVER_NAME!,
    serverRootCACertificate: read(env, 'TEMPORAL_TLS_SERVER_CA_CERT_PATH'),
    clientCertPair: { crt: read(env, 'TEMPORAL_TLS_CLIENT_CERT_PATH'), key: read(env, 'TEMPORAL_TLS_CLIENT_KEY_PATH') },
  };
}

// pg 패키지는 PGSSLMODE의 뜻이 libpq와 달라 직접 정한다. 서버를 확인하지 않는 방식은 받지 않는다.
function databaseTLS(env: NodeJS.ProcessEnv): PoolConfig['ssl'] {
  switch (env.PGSSLMODE) {
    case 'disable':
      return false;
    case 'verify-full':
      return { rejectUnauthorized: true, ...(env.PGSSLROOTCERT && { ca: read(env, 'PGSSLROOTCERT') }) };
    default:
      throw new ConfigError('PGSSLMODE는 verify-full이나 disable이어야 함');
  }
}
