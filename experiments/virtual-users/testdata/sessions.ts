// 합성 사용자 세션 둘. 클릭 수집을 실제 브라우저에서 확인할 때 쓴다(collect_test.go).
import { createRequire } from 'node:module';
import { join } from 'node:path';

const require = createRequire(join(import.meta.dirname, '../../../e2e/package.json'));
const { chromium } = require('@playwright/test') as typeof import('@playwright/test');

const [addr, typed] = process.argv.slice(2);
const browser = await chromium.launch();

async function open(session: string) {
  const context = await browser.newContext({ baseURL: `http://${addr}`, extraHTTPHeaders: { 'x-test-id': session } });
  const page = await context.newPage();
  await page.goto('/');
  return page;
}

// 같은 버튼을 빠르게 네 번 누르고, 장바구니에 갔다가 뒤로 와서 떠난다.
const rage = await open('s1.rage.0');
await rage.getByRole('button', { name: '연필 담기' }).click({ clickCount: 4 });
await rage.getByRole('heading').click();
await rage.getByRole('link', { name: '장바구니' }).click();
await rage.waitForURL('**/cart');
await rage.goBack();
await rage.waitForLoadState('networkidle');
await rage.context().close();

// 모든 자리를 한 번씩 누르며 주문을 마친다. 이름을 쓴 칸을 다시 누르고 Enter로도 보낸다.
const order = await open('s1.order.0');
for (const item of ['연필', '공책', '지우개']) await order.getByRole('button', { name: `${item} 담기` }).click();
await order.getByRole('link', { name: '장바구니' }).click();
await order.getByRole('link', { name: '상품 목록' }).click();
await order.getByRole('link', { name: '장바구니' }).click();
await order.getByRole('link', { name: '주문하기' }).click();
const recipient = order.getByLabel('받는 사람');
await recipient.pressSequentially(typed);
await recipient.click({ clickCount: 2 });
await order.getByRole('button', { name: '주문 제출' }).click();
await order.getByText('주문 완료').waitFor();
await recipient.press('Enter');
await order.getByText('주문 실패').waitFor(); // 장바구니가 비어 거부된다
await order.getByRole('link', { name: '상품 목록' }).click();
await order.waitForLoadState('networkidle');
await browser.close();
