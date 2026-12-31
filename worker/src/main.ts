// 전용 큐 external-ui-qa에서 external.run 활동만 받는 워커.
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { NativeConnection, Runtime, Worker } from '@temporalio/worker';
import pg from 'pg';
import { activities, MAX_CONCURRENCY, QUEUE } from './activity.ts';
import { PayloadCipher } from './codec.ts';
import { ConfigError, readConfig } from './config.ts';
import { errorCode } from './errors.ts';
import { processes } from './process.ts';
import { runQA } from './qa.ts';

async function main() {
  const config = readConfig(process.env, join(import.meta.dirname, '..', '..'));
  const cipher = await PayloadCipher.load(config.keyringFile);
  await processes(); // ps가 없으면 브라우저를 끝낼 수 없으므로 시작하지 않는다

  if (config.metricsAddress) {
    Runtime.install({ telemetryOptions: { metrics: { prometheus: { bindAddress: config.metricsAddress, unitSuffix: true, useSecondsForDurations: true } } } });
  }
  const pool = new pg.Pool({ ...config.db, max: MAX_CONCURRENCY, connectionTimeoutMillis: 5_000, query_timeout: 5_000 });
  // 처리하지 않으면 쉬는 연결이 끊길 때 프로세스가 끝난다. 다음 갱신이 새로 연결한다.
  pool.on('error', (err) => Runtime.instance().logger.warn('DB 연결이 끊김', { code: errorCode(err) }));
  const connection = await NativeConnection.connect({ address: config.address, tls: config.tls });
  try {
    const worker = await Worker.create({
      connection,
      namespace: config.namespace,
      taskQueue: QUEUE,
      maxConcurrentActivityTaskExecutions: MAX_CONCURRENCY,
      // SDK가 heartbeat를 모아 보내는 간격. 갱신 주기(15초)보다 길면 취소가 늦게 온다.
      maxHeartbeatThrottleInterval: '10s',
      workerDeploymentOptions: {
        version: { deploymentName: QUEUE, buildId: config.buildId },
        useWorkerVersioning: true,
        defaultVersioningBehavior: 'PINNED',
      },
      dataConverter: { payloadCodecs: [cipher], failureConverterPath: fileURLToPath(new URL('./failure-converter.ts', import.meta.url)) },
      activities: activities({
        renew: async (holder) => {
          const { rows } = await pool.query("SELECT slot_renew($1, interval '60 seconds') AS renewed", [holder]);
          return rows[0]?.renewed === true;
        },
        qa: (attempt, port, signal) => runQA(config.paths, attempt, port, signal),
        ports: config.ports,
      }),
    });
    await worker.run();
  } finally {
    await connection.close();
    await pool.end();
  }
}

main().catch((err: unknown) => {
  console.error(err instanceof Error ? err.message : '워커가 멈춤');
  process.exitCode = err instanceof ConfigError ? 2 : 1;
});
