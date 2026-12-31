// 뒤집기가 약한 단언과 재지 못한 단언을 가르는지 보는 시험 묶음이다. e2e/의 사본에 넣어 실행한다.
import { expect, test } from './fixtures';

test('단언이 값을 확인한다', { annotation: { type: 'tc', description: 'spec-strong' } }, async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('button')).toHaveText(['연필 담기', '공책 담기', '지우개 담기']);
  expect(await page.title()).toBe('데모 상점');
});

test('오류를 삼키고 기다리지 않는다', { annotation: { type: 'tc', description: 'spec-swallowed' } }, async ({ page }) => {
  await page.goto('/');
  expect(page.getByRole('heading')).toHaveText('없는 제목').catch(() => {});
});

test('실행되지 않는 단언이 있다', { annotation: { type: 'tc', description: 'spec-unreached' } }, async ({ page }) => {
  await page.goto('/');
  await expect(page).toHaveTitle('데모 상점');
  if (await page.getByRole('alert').isVisible()) {
    await expect(page.getByRole('alert')).toHaveText('오류');
  }
});

test('문구가 잠깐만 보인다', { annotation: { type: 'tc', description: 'spec-brief' } }, async ({ page }) => {
  await page.setContent('<output>처리 중</output><script>setTimeout(() => document.querySelector("output").remove(), 2000)</script>');
  await expect(page.getByRole('status')).toHaveText('처리 중');
});

test('뒤집을 값이 없다', { annotation: { type: 'tc', description: 'spec-no-value' } }, async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('button', { name: '연필 담기' })).toBeVisible();
  await expect(page.getByRole('status')).not.toHaveText('연필 담음');
});
