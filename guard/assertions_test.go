package guard

import (
	"slices"
	"testing"
)

func TestAssertionLines(t *testing.T) {
	got, err := AssertionLines([]byte(`import { expect, test } from './fixtures';
// expect(주석).toBe(1);
test('expect(문자열)', async () => {
  await expect(a)
    .toHaveText('x');
  expect(b).toBe(1); expect.soft(c).toBe(2);
  if (d) { expect(e).toBe('y'); }
});
export { expect };
`))
	if want := []int{4, 6, 6, 7}; err != nil || !slices.Equal(got, want) {
		t.Errorf("AssertionLines() = %v, %v, want %v", got, err, want)
	}
	if _, err := AssertionLines([]byte("expect(a")); err == nil {
		t.Error("닫히지 않은 괄호를 받음")
	}
}
