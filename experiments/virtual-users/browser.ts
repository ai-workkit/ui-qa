// 표준 입력의 명령을 한 줄씩 실행하고 바뀐 화면을 표준 출력에 한 줄로 쓴다. browser.go가 띄운다.
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import type { ElementHandle } from '@playwright/test';

// 라이브러리는 e2e/에 고정한 판을 쓴다.
const require = createRequire(join(import.meta.dirname, '../../e2e/package.json'));
const { chromium } = require('@playwright/test') as typeof import('@playwright/test');

const [addr, testID] = process.argv.slice(2);
const settle = 300; // 누른 뒤 화면 이동이나 요청이 시작되기까지 기다리는 시간(ms)
const maxText = 4000;

const browser = await chromium.launch({
  // 데모 주소만 바로 열고 나머지는 듣는 곳이 없는 프록시로 보내 실패하게 한다. 다른 주소로의 이동(redirect)도 막힌다.
  // 뒤의 규칙이 이긴다. <-loopback>은 127.0.0.1의 다른 포트도 프록시로 보낸다.
  proxy: { server: 'http://127.0.0.1:1', bypass: `<-loopback>,${addr}` },
});
const page = await browser.newPage({
  baseURL: `http://${addr}`,
  extraHTTPHeaders: { 'x-test-id': testID },
  acceptDownloads: false,
  serviceWorkers: 'block',
});

let handles: ElementHandle<HTMLElement | SVGElement>[] = [];

async function screen() {
  handles = [];
  for (const handle of await page.$$('a[href], button, input:not([type=hidden]), textarea, select, [role=button]')) {
    if (await handle.isVisible()) handles.push(handle);
  }
  const elements = await Promise.all(handles.map((handle, index) => handle.evaluate((el, index) => {
    const role = { A: 'link', INPUT: 'textbox', TEXTAREA: 'textbox', SELECT: 'select' }[el.tagName] ?? 'button';
    const field = el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement ? el : null;
    const clickable = field && ['button', 'submit', 'reset', 'checkbox', 'radio', 'image'].includes(field.type);
    const label = field?.labels?.[0]?.innerText || field?.placeholder || (clickable ? field?.value : '');
    return {
      index,
      role: clickable ? 'button' : role,
      name: (el.getAttribute('aria-label') || label || (field ? '' : (el as HTMLElement).innerText)).trim(),
      filled: Boolean(field && !clickable && field.value),
    };
  }, index)));
  return {
    path: new URL(page.url()).pathname,
    title: await page.title(),
    text: (await page.locator('body').innerText()).slice(0, maxText),
    elements,
  };
}

for await (const line of createInterface({ input: process.stdin })) {
  const { op, target, text } = JSON.parse(line) as { op: string; target: number; text?: string };
  let reply: object;
  try {
    // force는 가려지거나 꺼진 요소도 사람처럼 그 자리를 누른다.
    if (op === 'open') await page.goto('/');
    else if (op === 'click') await handles[target].click({ force: true, timeout: 5000 });
    else if (op === 'fill') await handles[target].fill(text ?? '', { timeout: 5000 });
    else if (op === 'back') {
      await page.goBack();
      if (page.url() === 'about:blank') await page.goForward(); // 첫 화면에서는 갈 곳이 없어 그대로 머문다
    }
    else throw new Error(`모르는 명령 ${op}`);
    await page.waitForTimeout(settle);
    await page.waitForLoadState('networkidle');
    // 막힌 이동은 브라우저의 오류 화면으로 남는다.
    if (new URL(page.url()).host !== addr) throw new Error('데모 밖으로 나가려 함');
    reply = await screen();
  } catch (e) {
    reply = { error: String(e) };
  }
  process.stdout.write(JSON.stringify(reply) + '\n');
}
await browser.close();
