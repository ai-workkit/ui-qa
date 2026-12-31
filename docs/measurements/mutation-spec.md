# spec 단언 뒤집기 측정

`e2e/tests/`의 데모 TC 6개 전체를 `uiqa mutate-spec`으로 한 번 잰 결과. 약한 단언을 찾는 측정이고 TC의 승인이나 판정이 아님

## 측정 조건

- 날짜: 2027-01-01
- 커밋: `91eb57f`. `e2e/`는 main `f13716a`와 같음
- 버전: macOS 27.0.1 arm64, Go 1.27.4, Node 24.21.0, Playwright 1.66.1
- 명령: README 「spec 단언 뒤집기」의 명령 그대로. 브라우저는 한 번에 하나, 4분 걸림
- 뒤집는 값: 단언에 적힌 문자열의 끝에 `_mutated`를 붙인 것

## 결과의 뜻

- 뒤집어도 통과한 단언 없음. 단언 14개에 적힌 값 19개를 모두 잡음
- 뒤집은 값이 단언에 들어갔고, 같은 화면에서 원래 값은 통과하고 뒤집은 값만 실패한 것을 19개 모두 확인함
- TC마다 뒤집기 앞뒤로 뒤집지 않은 실행이 통과함(12번). 다시 돌려야 했던 실행은 없음
- 불리지 않은 단언 없음

## 서버 이벤트 기대: 확인 못 함

- `e2e/expect/`에 파일이 없음. 기대값은 사람이 #14에서 정함
- 같은 커밋의 데모 TC 6개를 돌려 `uiqa mutate`로 재면 뒤집은 것 0개, 재지 않은 TC 6개(`needs_check`, `no_expectation`)이고 종료 코드 3
- 기대값이 들어오면 `uiqa mutate`로 다시 재서 이 문서에 더함. 도구가 살아남은 것을 찾는지는 [시험 묶음의 측정](mutation.md)에서 확인함

## 도구가 약한 단언을 찾는지

살아남은 것이 0개인 결과만으로는 도구가 찾지 못하는 것과 구분되지 않아, 약한 단언을 일부러 넣은 `mutate/testdata/spec/`을 같은 방식으로 돌림(`TestMeasureSpecChromium`)

| TC | 넣은 것 | 결과 |
|---|---|---|
| spec-strong | 값을 확인하는 단언 둘 | 잡음 4 |
| spec-swallowed | 기다리지 않고 오류를 삼키는 단언 | 살아남음 1 |
| spec-unreached | `if` 안에서 불리지 않는 단언 | 불리지 않은 단언 1, 잡음 1 |
| spec-brief | 2초 뒤 사라지는 문구 | 확인 못 함(`other_failure`) |
| spec-no-value | `toBeVisible`, `not.toHaveText` | 확인 못 함 2(`unsupported`) |

## 이 측정으로 알 수 없는 것

- 단언이 엉뚱한 요소를 보는지. 그 요소의 문구를 기대값으로 적었으면 뒤집을 때 실패하므로 잡은 것으로 나옴
- TC의 단계에는 있는데 spec에 단언이 없는 확인
- ubuntu 러너의 결과

아래는 `uiqa mutate-spec`이 만든 내용

## spec 단언 뒤집기 demo-1

- 뒤집을 값 19개: 잡음 19, 살아남음 0, 확인 못 함 0
- 뒤집지 않은 실행: 통과 12번

### 약한 단언(뒤집어도 통과)

- 없음

### 확인 못 함

- 없음

### 뒤집은 값 전체

| TC | 단언 | 원래 | 뒤집은 값 | 결과 |
|---|---|---|---|---|
| demo-items | demo-shop.spec.ts:5 `toHaveText` | 연필 1200원 연필 담기 | 연필 1200원 연필 담기_mutated | detected |
| demo-items | demo-shop.spec.ts:5 `toHaveText` | 공책 3500원 공책 담기 | 공책 3500원 공책 담기_mutated | detected |
| demo-items | demo-shop.spec.ts:5 `toHaveText` | 지우개 700원 지우개 담기 | 지우개 700원 지우개 담기_mutated | detected |
| demo-items | demo-shop.spec.ts:6 `toHaveText` | 연필 담기 | 연필 담기_mutated | detected |
| demo-items | demo-shop.spec.ts:6 `toHaveText` | 공책 담기 | 공책 담기_mutated | detected |
| demo-items | demo-shop.spec.ts:6 `toHaveText` | 지우개 담기 | 지우개 담기_mutated | detected |
| demo-add | demo-shop.spec.ts:12 `toHaveText` | 연필 담음 | 연필 담음_mutated | detected |
| demo-add | demo-shop.spec.ts:14 `toHaveText` | 연필 1개 1200원 | 연필 1개 1200원_mutated | detected |
| demo-add-twice | demo-shop.spec.ts:20 `toHaveText` | 연필 담음 | 연필 담음_mutated | detected |
| demo-add-twice | demo-shop.spec.ts:26 `toHaveText` | 연필 2개 2400원 | 연필 2개 2400원_mutated | detected |
| demo-add-twice | demo-shop.spec.ts:27 `toHaveText` | 합계 2400원 | 합계 2400원_mutated | detected |
| demo-cart | demo-shop.spec.ts:33 `toHaveText` | 연필 담음 | 연필 담음_mutated | detected |
| demo-cart | demo-shop.spec.ts:35 `toHaveText` | 공책 담음 | 공책 담음_mutated | detected |
| demo-cart | demo-shop.spec.ts:37 `toHaveText` | 연필 1개 1200원 | 연필 1개 1200원_mutated | detected |
| demo-cart | demo-shop.spec.ts:37 `toHaveText` | 공책 1개 3500원 | 공책 1개 3500원_mutated | detected |
| demo-cart | demo-shop.spec.ts:38 `toHaveText` | 합계 4700원 | 합계 4700원_mutated | detected |
| demo-order | demo-shop.spec.ts:44 `toHaveText` | 연필 담음 | 연필 담음_mutated | detected |
| demo-order | demo-shop.spec.ts:49 `toHaveText` | 주문 완료: order-1 | 주문 완료: order-1_mutated | detected |
| demo-open | seed.spec.ts:5 `toHaveTitle` | 데모 상점 | 데모 상점_mutated | detected |
