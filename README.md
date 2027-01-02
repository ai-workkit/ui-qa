# ui-qa

고객 화면의 기능을 Playwright로 E2E 확인하는 저장소다.

- 에이전트가 테스트를 만들고 고쳐도 단언(`expect`)과 기대값은 사람만 바꾼다
- 통과·실패는 서버 로그로 판정한다
- 가상 고객 실험은 별도 폴더(`experiments/virtual-users/`)에서 한다

`bot-record` 3단계(화면 QA)와 9단계(가상 고객 실험)를 구현한다. 설계 원본은 `ai-workkit/bot-record`의 `areas/03-ui-qa/README.md`, `areas/09-virtual-users/README.md`.

## 구조와 기술

<!-- archdeck:figure -->
<a href="README-diagrams/ui-qa-tech.svg#gh-light-mode-only"><img alt="ui-qa의 구조와 기술" src="README-diagrams/ui-qa-tech.svg"></a><a href="README-diagrams/ui-qa-tech.dark.svg#gh-dark-mode-only" style="display:none"><img alt="ui-qa의 구조와 기술" src="README-diagrams/ui-qa-tech.dark.svg"></a>

<details><summary>dg</summary>

```dg
fig ui-qa-tech "ui-qa의 구조와 기술" box=row
cols a b c d
rows r1 r2 r3 r4
node ci "CI" "GitHub Actions" icon=pipeline col=a row=r1
node guard "단언 보호" "Go, JS 토큰 분석" icon=approve col=b row=r1
node tc "TC" "YAML" icon=contract col=a row=r2
node run "TC 선택과 실행" "Go" icon=server col=b row=r2
node e2e "화면 테스트" "Playwright, Chromium" icon=screen col=c row=r2
node demo "데모 상점" "Go net/http, HTML" icon=server col=d row=r2
node judge "판정과 원인 분류" "Go 규칙 코드" icon=quality col=d row=r3
node out "증거와 실행 기록" "trace, 영상, JSON Lines" icon=file col=c row=r3
node temporal "작업 큐" "Temporal" icon=topic col=a row=r3
node worker "전용 워커" "TypeScript, Temporal SDK" icon=server col=b row=r3
node pg "실행 자리" "Postgres" icon=storage col=b row=r4
ci -> guard "git diff" k=sync
ci -> run "명령" k=sync
tc -> run k=rule
run -> e2e "프로세스" k=sync
e2e -> demo "HTTP" k=sync
e2e -> judge "JSON 보고서"
demo -> judge "로그 JSONL"
judge -> out "파일"
temporal -> worker "gRPC" k=ctrl
worker -> run "프로세스" k=ctrl
worker -> pg "SQL" k=ctrl
legend line sync "호출"
legend line rule "읽기"
legend line data "자료"
legend line ctrl "운영 전"
```

</details>
<!-- /archdeck:figure -->

| 무엇 | 기술 | 쓰는 곳 |
|---|---|---|
| 명령과 규칙 코드 | Go | `cmd/uiqa/`, `judge/`, `triage/`, `weekly/` |
| 화면 테스트 | TypeScript, Playwright Test, Chromium | `e2e/` |
| 단언 보호 | Go, git, JavaScript 토큰 분석기(tdewolff/parse) | `guard/`, `cmd/assertguard/` |
| TC와 규칙 파일 | YAML | `tc/`, `testcase/`, `triage/` |
| 데모 상점 | Go `net/http`, HTML, 서버 로그 JSON Lines | `demo/`, `serverlog/` |
| 실행 기록 | bot-record의 `record.Span`, JSON Lines | `runrecord/` |
| 전용 워커(배포 전) | TypeScript, Node.js, Temporal SDK, Ajv(JSON Schema), node-postgres | `worker/` |
| 가상 고객 실험(본 실험 전) | 로컬 모델의 OpenAI 호환 HTTP API, Playwright | `experiments/virtual-users/` |
| CI | GitHub Actions, golangci-lint | `.github/workflows/` |

## 언어

- 규칙 코드(단언 보호 검사기, 서버 로그 판정, 실패 원인 집계, 기록)는 Go. 다른 ai-workkit 저장소와 `record` 패키지를 공유하기 위함
- 화면 테스트는 TypeScript(`e2e/`). Playwright Test Agents(planner, generator, healer)는 `@playwright/test`에만 있음
- 전용 워커는 TypeScript(`worker/`). 판정은 하지 않고 `uiqa`를 부름. bot-runtime의 계약이 다른 언어에서도 지켜지는지 보는 자리

## 하는 일

- TC를 사람용과 에이전트용으로 나누고, 사람이 승인한 에이전트용 TC만 실행한다
- healer는 선택자 수정만 제안한다. 보호 경로에서 단언 변경이나 `test.skip`·`test.fixme` 추가가 나오면 실패로 집계한다
- TC가 선언한 기대 서버 이벤트(메서드, 경로, 상태, 이벤트 이름)를 서버 로그와 대조해 통과·실패·판정 불가와 근거 로그를 남긴다
- TC마다 trace와 영상을 증거로 남긴다
- 기획 문서에서 TC 초안을 만든다. 문서에 근거가 없는 내용은 단계가 되지 않고 `gaps`에 남는다
- 실패 원인을 제품 버그 / 자동화 버그 / 환경 장애 / flaky 4종으로 분류해 집계한다
- 가상 고객 실험: 자체 호스팅(로컬) 모델만으로 페르소나를 실행해 사용자가 막힌 지점을 모으고, 실제 신호와 겹치는 정도를 측정한다. 겹침이 사전 기준을 넘기 전까지 결과는 가설로 표시한다

## 하지 않는 일

- 단언과 기대값 작성·수정. 에이전트는 초안 PR만 낸다
- 결과 확정과 TC 승인. 사람이 한다
- 고객 화면·행동 기록을 외부 모델로 보내는 일

## 폴더

| 경로 | 내용 | 상태 |
|---|---|---|
| `.github/workflows/ci.yml` | 이 저장소 CI. Go 검사(`check`), 전용 워커(`worker`), 화면 테스트(`e2e`) | 있음 |
| `.github/workflows/assertguard.yml` | PR의 단언 변경과 승인 확인(「단언 보호」) | 있음 |
| `cmd/demo/` | 데모 서버 실행. `--addr 127.0.0.1:<포트> --log <파일> [--clicks <파일>]` | 있음 |
| `serverlog/` | 서버 로그 한 줄의 형식과 읽기 | 있음 |
| `cmd/assertguard/` | 보호 경로 단언·skip 변경 검사 명령 `check`와 승인 확인 `gate` | 있음 |
| `guard/` | 단언·skip 변경 검사 규칙, 수리 검사, 사람 승인 확인. 사례는 `guard/testdata/` | 있음 |
| `.github/CODEOWNERS` | 화면 테스트, TC, 실행 선택, 검사기, `.github/`의 소유자 | 있음 |
| `cmd/uiqa/` | `report-check`, `judge`, `evidence`, `record`, `agentdefs`, `heal`, `tc lint`, `run`, `draft`, `rerun`, `triage`, `mutate`, `mutate-spec`, `weekly`, `issue-draft`, `env-draft` 명령 | 있음 |
| `report/` | Playwright JSON 보고서 읽기와 실행 문제 검사(skip, 빈 실행 등) | 있음 |
| `agentdef/` | healer 정의에 제한을 넣는 변환 | 있음 |
| `heal/` | 작업 사본에서 healer 실행, 수리 검사, 제안 저장 | 있음 |
| `e2e/.claude/agents/`, `e2e/.mcp.json`, `e2e/specs/` | Playwright Test Agents 정의 | 있음 |
| `judge/` | 서버 로그 대조와 화면 비교 판정. 예시 기대값은 `judge/testdata/` | 있음 |
| `pageerror/` | Playwright trace에서 화면이 처리하지 못한 오류 읽기 | 있음 |
| `evidence/` | TC별 trace, 영상, 서버 로그, 판정 보관 | 있음 |
| `runrecord/` | TC 실행을 `record.Span`으로 만들어 JSON Lines에 남김 | 있음 |
| `triage/` | 실패 원인 후보, 확정 파일 `triage/<주>.yaml`, 환경 버그 등록 파일 `triage/bugs/environment.yaml`, 주간 분포 | 있음 |
| `weekly/` | 저장된 한 주의 실행 결과로 주간 보고 만들기. 합성 고정 자료는 `weekly/testdata/` | 있음 |
| `issuedraft/` | 실패한 TC 하나의 `create_issue` 초안. ontology 정의의 사본과 합성 고정 자료는 `issuedraft/testdata/` | 있음 |
| `docs/reports/` | 실제 실행의 주간 보고와 만드는 절차 | 절차만 있음 |
| `mutate/` | 기대값을 뒤집어 다시 판정하고, spec의 단언 값을 뒤집어 다시 실행. 시험 묶음은 `mutate/testdata/` | 있음 |
| `tc/` | 사람용·에이전트용 TC 정의(YAML). 형식과 승인 절차는 `tc/README.md` | 에이전트용 초안 5건 |
| `testcase/` | TC 파일 읽기, 검사, 쓰기 | 있음 |
| `draft/` | 기획 문서에서 TC 초안 만들기. 프롬프트는 `draft/prompt.md` | 있음 |
| `specs/` | 기획 문서. `demo-shop.md`는 합성 문서(`e2e/specs/`는 Playwright planner의 계획) | 있음 |
| `runner/` | 승인된 에이전트용 TC 선택과 Playwright 실행 | 있음 |
| `e2e/` | Playwright 프로젝트(TypeScript). seed 테스트 `tests/seed.spec.ts`, 데모 상점 TC의 테스트 `tests/demo-shop.spec.ts` | 있음 |
| `worker/` | Temporal 큐 `external-ui-qa`의 `external.run` 활동만 받는 워커. bot-runtime 계약의 고정 사본은 `worker/contract/` | 있음. 배포 전 |
| `e2e/expect/` | 기대값. 사람만 수정 | 계획 |
| `config_test.go` | `e2e/` 설정과 CI `e2e` job의 안전장치 검사, 테스트의 `tc` 주석과 `tc/`의 대조 | 있음 |
| `demo/` | 로컬 확인용 데모 웹앱과 구조화 서버 로그 | 있음 |
| `experiments/virtual-users/` | 가상 고객 실험. 페르소나, 로컬 모델 실행기, 실제 신호와의 대조 보고(`vu`). 실행 방법은 `experiments/virtual-users/README.md` | 장치만 있음. 본 실험 전 |
| `experiments/parallelism/` | 동시 실행 수에 따른 E2E 시간과 실패율 실험. kind 클러스터와 실행기 `bench`. 실행 방법은 `experiments/parallelism/README.md` | 장치만 있음. 본 측정 전 |
| `experiments/failure-cause/` | 실패 원인 판정의 오판율 실험. 일부러 넣은 결함과 실행기 `fc`. 실행 방법은 `experiments/failure-cause/README.md` | 장치만 있음. 본 실험 전 |
| `docs/` | 설계 메모, 측정 결과. v0.1 구현 계약은 `docs/design/v0.1.md`, v0.2는 `docs/design/v0.2.md` | 있음 |

## 데모 서버

```sh
go run ./cmd/demo --addr 127.0.0.1:20930 --log out/manual/_raw/server.jsonl
```

- 화면 `/`(상품 목록), `/cart`, `/checkout`. API와 이벤트 이름은 `docs/design/v0.1.md` #1 절
- `--addr`과 `--log`는 필수. 로그 파일이 이미 있으면 종료 코드 1
- `--clicks <파일>`을 적을 때만 클릭을 모음. 적지 않으면 화면과 요청 목록이 그대로이고, 화면 테스트는 적지 않고 띄움
  - 화면에 `demo/static/collect.js`를 넣고, 화면을 열거나 누를 때마다 파일에 한 줄(`at`, `session`, `type`, `path`, `target`)을 씀. 필드의 뜻은 `demo/clicks.go`의 `Event`
  - 입력한 값과 키 입력은 읽지 않음. 요소의 이름도 상점이 정한 것만 남기고 나머지는 서버가 `[가림]`으로 바꿈. 가림을 끄는 설정은 없음
  - `x-test-id`가 있는 합성 세션만 받음. 손으로 연 브라우저의 클릭은 남지 않음
  - 수집 요청(`POST /collect`)은 서버 로그에 남기지 않음. 판정이 제품의 쓰기로 세지 않게 함

## 화면 테스트

Node 버전은 `e2e/.node-version`. 데모 서버는 Playwright가 직접 띄움.

```sh
cd e2e
npm ci --ignore-scripts
npx playwright install chromium
npx tsc --noEmit
cd ..
go run ./cmd/uiqa tc lint
go run ./cmd/uiqa run --run <실행 id> --seed-when-empty
```

- `uiqa run`은 `audience: agent`이고 `status: approved`인 TC의 테스트만 실행함. 승인된 TC가 0개면 seed만 실행(`--seed-when-empty`가 없으면 3). 형식과 종료 코드는 `tc/README.md`
- 초안 테스트를 만드는 사람은 `e2e/`에서 `npx playwright test`를 직접 씀. CI는 `uiqa run`만 씀

| 환경 변수 | 기본값 | 뜻 |
|---|---|---|
| `UIQA_RUN_ID` | `local-<밀리초>` | 실행 id. 결과는 `out/<실행 id>/_raw/`(서버 로그, JSON 보고서, trace, 영상) |
| `UIQA_PORT` | `20930` | 데모 서버 포트. 호스트는 `127.0.0.1` 고정 |
| `UIQA_DEMO_BIN` | `go run ../cmd/demo` | 빌드한 데모 실행 파일 |

- 테스트는 `./fixtures`에서 `test`와 `expect`를 가져오고 `tc` 주석 하나를 붙임. seed가 아닌 주석 값은 `tc/`에 있는 에이전트용 TC의 id여야 함(`config_test.go`). 요청마다 `x-test-id: <실행 id>.<TC id>.<재시도 번호>`
- 같은 실행 id를 다시 쓰면 실행이 실패함. 이때 앞 실행의 `_raw/artifacts/`와 `report.json`은 Playwright가 지우거나 덮어씀
- trace 보기: `npx playwright show-trace ../out/<실행 id>/_raw/artifacts/<폴더>/trace.zip`

## TC 초안

저장소 루트에서 실행. 명령은 모델을 부르지 않고 파일만 쓴다. 모델은 부르는 쪽(bot-runtime 워커나 사람)이 부름

```sh
go run ./cmd/uiqa draft --spec specs/<name>.md --request <파일>
go run ./cmd/uiqa draft --spec specs/<name>.md --response <파일> --bot-version <커밋> \
  --trigger <human|schedule|interject|bot> [--tc tc] [--out out/spans.jsonl]
```

- `--request`는 모델 입력(지시문, 문서, 데모 앱의 요청 목록과 화면 HTML)을 JSON 파일로 씀. 있는 파일은 덮지 않음
- `--response`는 모델 응답 파일을 검사해 `tc/<id>.yaml` 초안(`status: draft`)을 만듦. `tc/`에 있는 id는 거부
- 응답 파일은 `text`, `provider`, `request_model`, `response_model`, `input_tokens`, `output_tokens`, `truncated`. `text`의 모양은 `draft/prompt.md`
- 근거 인용이 없거나 문서에 없는 단계, 앱에 없는 요청을 쓰는 단계는 `gaps`로 옮김. 규칙은 `docs/design/v0.2.md` #10 절
- gap의 인용과 겹치는 단계는 지우고 그 수를 출력함. 문서에 있는 5자 이상 인용만 비교함. 문서의 제목에 없는 `section`은 응답 전체를 거부
- 실행마다 `record.Span` 한 줄(`bot.task_key`는 `ui-qa/draft/<name>`). 거부한 응답은 `failure`, `response_invalid`. `tc/`를 읽지 못하면 `failure`, `tc_unreadable`
- 커밋과 PR은 사람이 함. 인용이 문서에 있어도 단계가 그 뜻과 맞는지는 사람이 확인함
- 종료 코드: 0 초안을 만듦, 2 인자 오류·문서 형식이나 64KiB 초과, 3 응답을 쓸 수 없음·`tc/`를 읽지 못함, 4 파일이나 span 쓰기 실패(이번에 만든 TC 파일은 지움)

## 결과 파일 쓰기

- `results.json`, `triage.json`, `selection.json`, `mutation.json`, `--doc` 파일, 주간 보고는 같은 폴더의 임시 파일(`.new-*`)에 쓴 뒤 옮김. 쓰기가 실패하면 대상 파일이 남지 않고 있는 파일은 덮지 않음
- 옮길 때 하드 링크를 씀. 하드 링크가 안 되는 파일 시스템에서는 쓰기 실패

## 서버 로그 판정

```sh
go run ./cmd/uiqa judge --run <실행 id> [--expect e2e/expect] [--summary <파일>] [--page-errors]
```

- 입력은 `out/<실행 id>/_raw/`의 `report.json`, `server.jsonl`과 기대값 폴더. 결과는 `out/<실행 id>/results.json`(이미 있으면 덮지 않고 4)
- 기대값은 `<TC id>.yaml`. 사람만 `e2e/expect/`에 추가·수정

```yaml
version: 1
tc: demo-order
ordered: true
events:
  - {method: POST, path: /api/cart, status: 201, event: cart.item_added}
  - {method: POST, path: /api/orders, status: 201, event: order.submitted}
screens:
  - {name: order-done, max_diff_ratio: 0.01}
```

| 필드 | 규칙 |
|---|---|
| `version` | 1 |
| `tc` | 파일 이름과 같음. `^[a-z0-9][a-z0-9-]{1,62}$` |
| `ordered` | 필수. `true`면 로그 줄의 순서도 비교 |
| `events` | 1개 이상. `method`는 대문자, `path`는 `/`로 시작하고 `?` 없음, `status`는 100~599, `event`는 `^[a-z_]+\.[a-z_]+$` |
| `screens` | 선택. `name`은 TC id 형식이고 겹치지 않음, `max_diff_ratio`는 0 이상 1 미만 |

- 모르는 필드, 빠진 필드, 중복 키, 두 번째 문서는 오류
- `--expect`에 적은 폴더가 없거나 폴더가 아니면 오류. 적지 않았고 `e2e/expect/`가 없으면 기대값 없이 판정
- 기대값 폴더의 `.yml`, 대문자 확장자(`.YAML`), 이름이 TC id 형식이 아닌 `.yaml` 파일은 오류. 하위 폴더는 보지 않음
- 기대값 파일이 있는데 보고서에 없는 TC는 `not_in_report <TC>`와 `::warning::`으로 표시하고 `results.json`의 `not_in_report`와 요약에 남김. 승인 전 TC의 기대값도 여기에 나오므로 판정 수와 종료 코드는 그대로. 일부만 돌리는 `rerun`은 표시하지 않음
- 기대값에 없는 요청 가운데 `GET`, `HEAD`, `OPTIONS`가 아닌 것은 `unexpected_write`로 실패
- 화면은 `testInfo.attach('screen:<name>', ...)`의 PNG와 `<기대값 폴더>/screens/<TC id>/<name>.png`를 비교. 색 허용값 없음
- `pass`, `fail`, `undecidable`(로그나 첨부로 정할 수 없음), `needs_check`(기대값이나 기준 화면이 없음, 허용 비율 안의 차이). `needs_check`는 `::warning::`을 내고 통과 수에 넣지 않음
- 종료 코드: 0 통과(`needs_check` 포함), 1 실패, 2 인자나 기대값·기준 화면 오류, 3 판정 불가(TC 0개, 판정할 수 없는 보고서 포함), 4 저장 실패

### 화면의 JavaScript 오류

`--page-errors`를 주면 TC마다 `trace.zip`에서 화면이 처리하지 못한 오류(잡지 않은 예외와 Promise 거절)를 찾음. 주지 않으면 전과 같음. CI에서는 켜지 않음

| 경우 | 판정 | 이유 코드 |
|---|---|---|
| 통과한 TC의 화면에서 오류가 남 | `needs_check` | `page_error` |
| trace가 없거나 읽지 못함. 확인하지 않은 Playwright 판 | `undecidable`. 이미 `fail`이나 `undecidable`이면 그대로 | `trace_unreadable` |
| 이미 `fail`이나 `undecidable`인 TC의 화면에서 오류가 남 | 그대로. 이유만 덧붙임 | `page_error` |

- 사람이 정한 기대값이 아니므로 실패로 만들지 않음. 알면서 두는 오류를 빼는 목록은 없음
- 새 창과 테스트가 따로 연 context의 오류도 나옴. `console.error`와 실패한 요청은 세지 않음
- 이유에는 오류 이름, 글, 스크립트 경로와 줄 번호를 200자까지, TC마다 5가지까지 실음. 주소의 호스트와 쿼리는 빼지만 오류 글은 가리지 않음. 글은 화면에서 온 문구라 이슈 초안에는 넣지 않음
- trace는 Playwright의 내부 형식이라 1.66.1에서만 읽음. Playwright를 올리면 `pageerror`의 테스트가 실패하니 형식을 확인하고 `PlaywrightVersion`을 함께 고침
- `triage classify`의 `action_timeout`(자동화 버그)은 로그 누락과 화면 실패만 있을 때의 규칙이라, 오류가 함께 난 TC에는 맞지 않음
- `rerun`은 오류를 찾지 않음

## TC별 증거

```sh
go run ./cmd/uiqa evidence --run <실행 id>   # judge 뒤에 실행
```

```text
out/<실행 id>/<TC id>/
  trace.zip          통과한 TC는 필수
  video.webm         통과한 TC는 필수. 화면을 열기 전에 실패하면 없음
  server-log.jsonl   이 TC의 로그 원문. 줄이 없으면 빈 파일
  verdict.json       판정과 근거
  screens/<이름>.png  screen: 첨부가 있을 때
  manifest.json      파일 이름, 크기, sha256, 없는 파일과 이유
```

- 같은 이름의 첨부가 여럿이면 `video.2.webm`, `screens/<이름>.2.png`
- 첨부는 `_raw/artifacts/` 아래의 일반 파일만 복사. 파일 하나 100MiB, 실행 전체 1GiB까지
- 내용이 0바이트인 첨부(`path`와 `body`가 모두 없는 첨부 포함)는 파일을 만들지 않고 `manifest.json`의 `missing`에 적음
- 대상 주소의 호스트가 `127.0.0.1`이 아니면 만들지 않음. trace에 DOM, 요청, 응답이 들어가고 가림 기능이 없음
- 종료 코드: 0, 2 인자 오류, 3 보고서나 판정 결과가 없거나 서로 맞지 않음, 대상이 `127.0.0.1`이 아님, 4 복사 실패, 상한 초과, 폴더가 이미 있음, 통과한 TC에 trace나 영상이 없거나 첨부가 비었음
- CI artifact `ui-qa-evidence-<실행 id>`: `out/<실행 id>/`에서 `_raw/artifacts/`를 뺀 것
- 보관 기간 14일(`ci.yml`의 `EVIDENCE_RETENTION_DAYS`). 로컬 `out/`은 자동으로 지우지 않음
- 공개 저장소의 artifact는 로그인한 사람이 받을 수 있음. 합성 데이터만 쓰는 데모라서 허용

## 실행 기록

```sh
go run ./cmd/uiqa record --run <실행 id> --trigger <human|schedule|interject|bot> --bot-version <커밋> \
  --repository <소유자/저장소> [--pr <번호>] [--base <커밋> --head <커밋>] [--output-base <URL>] [--out out/spans.jsonl]
```

- `judge` 뒤에 실행. TC 하나에 `bot-record` e123192000be의 `record.Span` 한 줄을 `out/spans.jsonl` 끝에 붙임

| 속성 | 값 |
|---|---|
| `bot.id`, `bot.data_scope` | `ui-qa`, `internal` |
| `bot.version`, `bot.trigger` | `--bot-version`, `--trigger`. CI는 실행한 커밋, 이벤트 계정이 `Bot`이면 `bot` 아니면 `human` |
| `bot.task_key` | `ui-qa/<TC id>` |
| `bot.execution_status` | `pass`·`fail`은 `success`, `undecidable`·`needs_check`는 `undecidable`, Playwright `timedOut`은 `timeout`. 단언 검사를 하지 못한 실행은 모두 `failure` |
| `bot.repository`, `bot.pr_number`, `bot.review_sha` | `--pr`가 있을 때. `review_sha`는 `--head`를 해석한 40자 커밋 SHA이고 해석하지 못하면 넣지 않음 |
| `bot.expected_source`, `bot.rule_version` | 기대값이 있으면 `human`과 기대값 파일 digest |
| `bot.output_ref` | `--output-base`가 URL이면 `<base>#<TC id>`, 폴더면 `<base>/<TC id>`, 없으면 넣지 않음 |
| `bot.latency_ms` | 테스트 시간 |
| `bot.uiqa.tc_id`, `bot.uiqa.attempt`, `bot.uiqa.verdict` | TC id, 재시도 번호, 화면 판정 |
| `bot.uiqa.reason` | 첫 이유 코드. 통과면 없음 |
| `bot.uiqa.assertguard` | `--base`·`--head`를 주면 `pass`나 `violation`, 검사하지 못하면 `error`, 없으면 `not_run` |

- 로그 원문, 화면 문구, 오류 문구는 넣지 않음
- 판정 결과가 없거나 읽지 못하거나 TC가 0개면 `ui-qa/run`, `failure`, `no_results` span 하나를 남기고 3
- 종료 코드: 0 기록함(판정과 무관), 2 인자 오류, 3 판정 결과 없음 또는 단언 검사를 하지 못함(둘 다 span을 남김), 4 `Validate` 실패(한 줄도 쓰지 않음)나 파일 쓰기 실패
- CI artifact `ui-qa-spans-<실행 id>`. 보관 기간은 증거와 같음
- `bot.uiqa.run_id`는 `--run`. 다시 실행한 TC는 원래 TC와 `bot.task_key`, `bot.uiqa.attempt`가 같아 이 값으로 구분함. 원인 후보는 확정 전의 값이라 span에 넣지 않음

## 전용 워커

`worker/`는 Temporal의 작업 큐 `external-ui-qa`에서 `external.run` 활동만 받아 `uiqa run`, `judge`, `evidence`를 차례로 돌리고 출력(`output.v1`)과 실행 기록(`record.Run`)을 돌려준다. 계약은 bot-runtime의 `docs/design/tasks/rt-uiqa.md`다. 모델은 부르지 않는다.

```sh
go build -o bin/ ./cmd/uiqa ./cmd/demo
(cd e2e && npm ci --ignore-scripts && npx playwright install chromium)
(cd worker && npm ci --ignore-scripts)
node worker/src/main.ts
```

| 환경 변수 | 필수 | 값 |
|---|---|---|
| `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE` | 예 | Temporal 주소(`호스트:포트`)와 네임스페이스 |
| `TEMPORAL_TLS_SERVER_CA_CERT_PATH`, `TEMPORAL_TLS_CLIENT_CERT_PATH`, `TEMPORAL_TLS_CLIENT_KEY_PATH`, `TEMPORAL_TLS_SERVER_NAME` | mTLS 서버면 넷 모두 | 모두 비우면 평문. 일부만 있으면 시작하지 않음. 시작할 때 한 번 읽으므로 인증서를 바꾸면 다시 시작함 |
| `TEMPORAL_CODEC_KEYRING_FILE` | 예 | 페이로드 암호화 키 파일. 없거나 잘못되면 시작하지 않음 |
| `WORKER_BUILD_ID` | 예 | 배포 버전. 배포 이름은 큐 이름. 같은 큐의 워크플로 워커와 같은 값 |
| `UIQA_WORKER_PORTS` | 예 | 데모 서버가 쓸 `127.0.0.1` 포트 둘. `21801,21802`처럼 적음 |
| `PGHOST`, `PGPORT`, `PGUSER`, `PGDATABASE`, `PGSSLMODE`, `PGSSLROOTCERT` | 마지막 말고 예 | `PGSSLMODE`는 `verify-full`이나 `disable`(로컬) |
| `WORKER_DATABASE_PASSWORD_FILE` | 예 | DB 비밀번호 파일 |
| `WORKER_METRICS_ADDRESS` | 아니요 | SDK 지표를 `/metrics`로 낼 주소. 비우면 내지 않음 |

- 큐의 현재 버전을 `WORKER_BUILD_ID`로 정해야 작업이 온다
- `GH_TOKEN`, `GITHUB_TOKEN`, `ANTHROPIC_API_KEY`, `WORKER_ANTHROPIC_KEY_FILE`, `PGPASSWORD`가 있으면 시작하지 않는다
- 증거는 `out/<작업 해시>-<활동 해시>-<시도 번호>/`에 남는다. `task.json`에 원래 `task_id`가 있다. 앞부분이 같으면 같은 작업이다
- 자리를 잃거나 상한을 넘거나 취소되면 `uiqa`가 띄운 프로세스를 찾아 끝낸 뒤 활동을 끝낸다. 프로세스 그룹, 실행마다 다른 `TMPDIR`, 부모와 자식 관계로 찾는다
  - 새 세션으로 떠나면서 `TMPDIR`를 지우거나 바꾼 프로세스는 부모가 2초 안에 끝나면 찾지 못해 남을 수 있다. macOS는 시스템에 든 명령(`/bin/sh` 등)의 환경 변수를 보여 주지 않아 같은 일이 생긴다
  - `ps` 명령이 있어야 한다. 도중에 `ps`를 쓸 수 없게 되면 `uiqa`의 프로세스 그룹과 이미 세운 프로세스만 끝내고 활동은 실패한다
  - 컨테이너에서는 PID 1이 끝난 자식을 거두는 init이어야 한다
- `uiqa`, 데모 서버, 브라우저는 워커와 같은 사용자로 돈다. 비밀값을 환경 변수로 넘기지는 않지만 코덱 키, 클라이언트 인증서 키, DB 비밀번호 파일은 같은 사용자라 읽을 수 있다. 배포할 때 이 프로세스들을 그 파일을 읽지 못하는 다른 사용자로 띄워야 막힌다. 지금 워커에는 사용자를 바꿔 띄우는 기능이 없다
- 오류 문구와 워커 로그에는 화면 글을 넣지 않는다. `uiqa`와 Playwright의 출력은 `out/<실행 id>/_raw/command.log`에만 있다
- 이 저장소에 든 테스트를 실행한다. PR의 코드는 받아 실행하지 않으므로 GitHub 이벤트로 온 작업은 `external_task`로 거부한다. PR의 화면 QA는 이 저장소의 Actions가 한다

확인

```sh
cd worker
npx tsc --noEmit
npm test
npm run integration
```

- `npm test`는 `worker/contract/`의 골든 벡터를 모두 실행한다. 사본은 `worker/contract/SOURCE`에 적은 커밋의 파일이고 해시가 다르면 실패한다. 바꿀 때는 그 커밋의 `git ls-tree -r` 값으로 `SOURCE`도 고친다
- `npm run integration`은 `temporal`, `initdb`, `postgres`, `go`, `git`이 PATH에 있어야 한다. 임시 폴더와 `127.0.0.1`의 빈 포트에 서버를 띄우고 끝나면 지운다. CI에서는 돌리지 않는다

## 실패 원인 분류

저장소 루트에서 `judge` 뒤에 실행.

```sh
go run ./cmd/uiqa rerun --run <실행 id> [--expect e2e/expect]   # out/<실행 id>-r1/
go run ./cmd/uiqa triage classify --run <실행 id>               # out/<실행 id>/triage.json
go run ./cmd/uiqa triage lint [--dir triage]
go run ./cmd/uiqa triage report --week 2026-W52 --runs <폴더> [--dir triage]
```

- `rerun`은 `fail`과 `undecidable`인 TC를 한 번 더 실행하고 판정함. 건너뛴 TC는 뺌. 원래 판정은 그대로이고 CI도 실패로 끝남. 전체 상한 5분
- `classify`는 아래 표를 위에서부터 보고 처음 맞는 줄을 후보로 정함. 맞은 규칙은 모두 `rules`에 남김. 오류는 첫 줄만 보고 `triage.json`에 문구를 넣지 않음
- 환경 규칙이 맞은 실패에는 후보와 관계없이 증상 이름 `symptom`을 남김. 다시 실행해 통과한 실패도 같음. 묶는 데만 쓰고 후보를 바꾸지 않음

| 규칙 | 조건 | 후보 |
|---|---|---|
| `not_reproduced` | 다시 실행한 판정이 `pass`나 `needs_check` | `flaky` |
| `connection` | 연결 거부, 이름 해석 실패 같은 네트워크 오류 코드 | `environment` |
| `navigation_timeout` | `page.goto`·`reload`·`goBack`·`goForward`, `apiRequestContext.*`의 시간 초과 | `environment` |
| `log_unreadable` | 서버 로그를 읽지 못함 | `environment` |
| `skipped` | 테스트를 건너뜀 | `automation` |
| `action_timeout` | `locator.*`의 시간 초과이고 이유가 `missing`, `screen_failed`뿐 | `automation` |
| `server_log` | `missing`, `mismatch`, `out_of_order`, `unexpected_write` | `product` |
| | 그 밖 | `unclassified` |

### 확정 절차

1. 그 주의 CI artifact `ui-qa-evidence-<실행 id>`를 `gh run download <run> -D <폴더>/<run>`으로 받음
2. `triage report`의 「확정할 실패」를 보고 증거를 확인
3. 사람이 `triage/<주>.yaml`에 원인을 적어 PR로 올림. 확정한 사람은 커밋 기록으로 봄

```yaml
version: 1
week: 2026-W52
confirmed:
  - {run: 1234567890-1, tc: demo-order, cause: product, note: 주문 API가 500을 돌려줌}
```

- `cause`는 `product`, `automation`, `environment`, `flaky`. `note`는 필수, 한 줄 1~200자
- `run`은 원래 실행 id(`-r1`은 거부), 결과를 남기지 못한 실행의 `tc`는 `_run`
- 주는 UTC 기준 ISO 8601 주이고 `selection.json`의 `started_at`으로 정함. 한국 시각으로는 월요일 09:00에 시작
- 보고는 확정 수와 미확정 후보 수를 다른 칸에 적고 더하지 않음. seed 실행과 다시 실행은 세지 않음
- 종료 코드: 0, 1 `lint`가 오류를 찾음, 2 인자·주·확정 파일 오류나 없는 실패의 확정, 3 판정 결과·보고서·실행 폴더를 읽지 못함이나 그 주의 실행 0개, 4 `triage.json`이나 `selection.json`이 이미 있음

## 환경 버그 추적

환경 탓 실패도 고칠 버그로 다룸. 알아야 할 버그, 등록 파일 형식, 고치는 순서는 `docs/environment-bugs.md`

```sh
go run ./cmd/uiqa env-draft --week 2026-W52 --runs <폴더> --container <이슈 저장소> --repository <실행 저장소> \
  [--dir triage] [--key <묶음> [--evidence-ref <객체 ID>] [--situation <파일>]]
```

- 대상: `environment`로 확정한 실패와, 확정 전이지만 환경 규칙이 맞은 실패. 판정이 `undecidable`이거나 다시 실행해 통과한 것도 들어감. 다른 원인으로 확정한 것은 뺌
- TC마다가 아니라 묶음마다 초안 하나. 등록한 버그가 있으면 그 버그로, 없으면 같은 증상으로 묶음. 같은 증상의 원인이 같은지는 사람이 확인함
- 증거 링크는 `--repository`의 실행 화면으로 만듦. 이슈를 올릴 `--container`와 다를 수 있음
- 결과는 `out/_env/<주>/<묶음>/`의 `issue.json`, `body.md`. 게시하지 않음
- 이슈가 있거나 고친 버그는 만들지 않음. 고친 뒤에 다시 났으면 재발 초안을 만듦
- 증상도 버그도 모르는 실패는 묶지 못한 것으로 출력함. 확정 항목에 `bug`를 적으면 묶임
- 종료 코드: 0, 2 인자·주·확정 파일·등록 파일 오류나 그 주에 없는 `--key`, 3 실행 자료를 읽지 못함·그 주의 실행 0개·넣을 수 없는 값, 4 폴더가 이미 있음, 쓰기 실패, 본문 65536바이트 초과

## 주간 보고

저장소 루트에서 끝난 주를 대상으로 함. 모으기, 확정, 보고 절차는 `docs/reports/README.md`

```sh
go run ./cmd/uiqa weekly --week 2026-W52 --runs <폴더> [--tc tc] [--triage triage/2026-W52.yaml] \
  [--env-bugs triage/bugs/environment.yaml] [--out docs/reports/2026-W52.md]
```

| 지표 | 정의 |
|---|---|
| 실행 수 | `mode`가 `approved`이고 판정 결과가 있는 실행. seed 실행, 결과를 남기지 못한 실행(seed 포함), `selection.json`이 없는 폴더는 따로 적음. 다시 실행은 세지 않음 |
| TC 실행 수, 판정별 수 | 「실행 수」에 든 실행의 `results.json` 결과 수 |
| flaky율 | 확정된 `flaky` 수 / TC 실행 수. `_run`의 확정은 TC 실행이 아니라 분자에서 뺌. 미확정 `flaky` 후보 수를 따로 적음 |
| 단언 보호 위반 | 위반이 나온 실행 수 / 검사한 실행 수. `seed`와 `approved` 모두. 검사하지 않은 실행 수와 코드별 개수를 함께 적음. `단언-승인`으로 승인한 변경도 들어감 |
| 실패 원인 분포 | 「실패 원인 분류」의 주간 분포. 확정과 후보를 다른 칸에 적음 |
| 환경 버그 | 「환경 버그 추적」의 묶음별 횟수, 처음과 마지막 시각, 상태. 고치지 않은 버그는 이 주에 나지 않아도 적음. 고친 뒤에 다시 난 버그는 그 수를 적음 |
| 에이전트 TC 비율 | `approved` TC 가운데 `agent`의 비율과 `draft` 수. 보고를 만든 때의 `tc/` 기준 |

- 비율은 백분율(소수점 첫째 자리)과 분자, 분모를 함께 적음. 분모가 0이면 `자료 없음(0건)`
- 잰 것이 없는 칸은 0이 아니라 `자료 없음`. 0은 재서 0이 나온 것만 뜻함
  - approved 실행이 없는 주: TC 실행 수, 판정별 수, 실패 원인 분포, 환경 버그
  - 실패가 있는데 하나도 확정하지 않은 주: flaky율. 미확정 실패 수를 함께 적음
  - 실패한 실행에 원인 후보(`triage.json`)가 하나도 없는 주: 미확정 flaky 후보. 일부만 없으면 빠진 실행 수를 분포에 적음
- 보고에는 숫자, 실행 id, TC id, 위반 코드, 확정 항목의 `note`만 넣음. 로그와 화면 문구는 넣지 않음
- 단언 보호 결과는 PR의 CI 실행이 `out/<실행 id>/assertguard.json`에 남김. 위반은 그 단계를 실패로 만들지 않음. push 실행은 「검사하지 않은 실행」
- 종료 코드: 0, 2 인자·주·확정 파일·환경 버그 등록 파일·TC 파일 오류나 끝나지 않은 주, 3 그 주의 실행 0개나 실행 자료를 읽지 못함, 4 파일 쓰기 실패나 이미 있음

## 이슈 초안

저장소 루트에서 `judge`, `evidence` 뒤에 실행. 게시하지 않고 토큰을 읽지 않음

```sh
gh run download <run> -n ui-qa-evidence-<실행 id> -D out/<실행 id>   # CI 실행의 초안을 만들 때
go run ./cmd/uiqa issue-draft --run <실행 id> --tc <TC id> --container <소유자/저장소> --evidence-url <artifact URL> \
  [--trace-url <URL>] [--evidence-ref <객체 ID>] [--situation <파일>]
```

- 대상은 `mode`가 `approved`인 실행에서 판정이 `fail`인 TC
- 결과는 `out/<실행 id>/_issue/<TC id>/`의 `issue.json`, `body.md`. 사람은 상황 설명(`--situation`, 8KiB까지)만 씀
- `--evidence-url`은 `https://github.com/<소유자>/<저장소>/actions/runs/<숫자>/artifacts/<숫자>`, `--trace-url`은 IP 주소와 `localhost`가 아닌 `https` 주소. 둘 다 사용자 정보, 질의 문자열, `#` 없음
- 재현 명령에 들어가는 `selection.json`의 커밋은 40자나 64자 해시, 파일은 `e2e/tests` 기준 `.spec.ts` 경로(영문, 숫자, `.`, `_`, `-`, `/`)만 허용함. 커밋이 비어 있으면 `git checkout` 줄을 뺌
- 제목, 본문, 링크에 로컬 경로, 토큰 모양, 이메일 주소가 있으면 파일을 만들지 않고 규칙 이름만 출력함
- `--evidence-ref`나 상황 글이 없으면 `issue.json`의 `missing`에 남고, 남은 것이 있는 초안은 `issuedraft.Submit`이 게시를 거부함
- `issuedraft.Proposer`가 온톨로지 제안 API(`POST /v1/proposals`)에 초안을 제안함. 이슈를 직접 만들지 않고, 사람이 승인한 뒤 `bot-guard`가 만듦
  - 같은 실행이 같은 초안을 다시 보내면 제안은 하나. 다른 실행이 같은 실패로 또 제안하면 `dedupe_key`가 같아 온톨로지가 거부함
  - 아직 부르는 명령이 없음. `create_issue`의 제안자 봇에 `ui-qa`가 없고(온톨로지), 봇 정의의 `actions`도 비어 있어(`bot-runtime`) 지금 제안하면 거부됨
- 종료 코드: 0 초안을 만듦, 2 인자·링크 오류, 커밋·파일 값의 형식 오류, 대상이 아닌 TC, TC 파일 변경, 3 실행 자료 없음이나 넣을 수 없는 값, 4 폴더가 이미 있음, 쓰기 실패, 본문 65536바이트 초과

### 추가 질문 수 기록

- 세는 값: 이슈마다 재현 환경이나 증거를 다시 물은 댓글 수
- 초안을 쓰기 전과 쓴 뒤의 이슈 번호와 수를 사람이 `docs/measurements/issue-questions.md`에 적음

## 기대값 뒤집기

저장소 루트에서 끝난 실행을 대상으로 함. 브라우저를 다시 띄우지 않고 같은 보고서와 서버 로그로 다시 판정

```sh
go run ./cmd/uiqa mutate --run <실행 id> [--expect e2e/expect] [--doc <Markdown 파일>]
```

- 원래 기대값으로 `pass`인 TC만 잼. 나머지는 「재지 않은 TC」
- 값 하나씩 뒤집음: 이벤트의 메서드·경로·상태·이름, `ordered: true`의 이웃한 두 이벤트 순서, 기준 화면의 색 반전과 단색 채우기
- `detected`(판정 `fail`), `survived`(`pass`나 `needs_check`, 약한 기대값), `undecidable`
- `--doc` 경로에 무언가 있거나 경로를 확인할 수 없으면 `mutation.json`도 쓰지 않고 4. 상위 폴더가 없을 때도 같고 폴더를 만들어 주지 않음
- 결과는 `out/<실행 id>/mutation.json`. 뒤집은 값은 메모리에만 있고 기대값 파일은 고치지 않음
- 살아남은 것은 `::warning::`으로 보고만 함. 고치는 일은 사람이 함
- 종료 코드: 0, 2 인자나 기대값 오류, 3 보고서·로그를 읽지 못함, 재지 못한 TC가 있음, 뒤집은 것이 0개, 4 `mutation.json`이나 `--doc` 파일이 이미 있음, `--doc`의 상위 폴더가 없음, 쓰기 실패
- 시험 묶음의 측정 결과는 `docs/measurements/mutation.md`

### spec 단언 뒤집기

`e2e/tests/`의 `expect`에 적힌 문자열을 하나씩 뒤집어 그 테스트만 다시 실행하고, 뒤집어도 통과하는 단언을 찾음

```sh
(cd e2e && npm ci --ignore-scripts)
go build -o bin/ ./cmd/demo ./cmd/uiqa
UIQA_DEMO_BIN="$PWD/bin/demo" bin/uiqa mutate-spec --run <실행 id> [--commit HEAD]
```

- 커밋의 `e2e/`를 `out/<실행 id>/_spec/`에 풀어 그 사본에서만 뒤집음. 저장소의 spec과 기대값은 고치지 않음
- 승인되지 않은 TC의 테스트도 돌림. 약한 단언을 찾는 측정이고 TC의 판정이 아님
- `detected`(뒤집은 값 때문에 실패), `survived`(뒤집어도 통과, 약한 단언), `undecidable`(확인 못 함). 뒤집은 값이 쓰이지 않았거나 다른 이유로 실패한 것은 확인 못 함
- 뒤집기 앞뒤에 뒤집지 않은 실행이 통과해야 결과를 씀. 불리지 않은 단언도 줄 번호로 적음
- 결과는 `out/<실행 id>/mutation-spec.json`과 `mutation-spec.md`. 브라우저는 한 번에 하나만 뜨고 값마다 5초쯤 걸림
- 종료 코드: 0, 2 인자나 커밋 오류, 3 측정하지 못했거나 확인 못 한 것이 있음, 4 결과를 쓰지 못함
- 데모 TC 전체의 측정 결과는 `docs/measurements/mutation-spec.md`

## 단언 보호 검사

```sh
go run ./cmd/assertguard check --base origin/main --head HEAD [--json <파일>]
```

- merge-base와 head의 파일 내용을 비교. 보호 경로는 `e2e/tests/**`, `e2e/expect/**`, `e2e/playwright.config.ts`, `e2e/tsconfig.json`, npm 설정 파일(`e2e/package.json`, `e2e/package-lock.json`, `e2e/npm-shrinkwrap.json`, `e2e/.npmrc`, `e2e/binding.gyp`, 저장소 루트의 `package.json`). `tc/**`는 승인 상태를 검사(`tc/README.md`는 제외)
- 결과 JSON(`violations`, `selectors`, `review`)은 stdout, `--json`을 주면 파일. 위반 요약은 stderr
- 종료 코드: 0 통과, 1 위반, 2 인자 오류, 3 확인 실패(git 실패, 없는 커밋, 심볼릭 링크, 서브모듈), 4 결과 저장 실패
- CI `e2e` job은 PR 실행에서 `check` 결과를 증거 artifact에 남김(주간 보고의 집계 자료). 병합을 막지 않음
- `go run`은 0이 아닌 종료 코드를 1로 바꿈. 코드를 구분하는 호출은 빌드한 파일로 실행
- `.github/workflows/assertguard.yml`의 「단언 보호」 job이 PR마다 아래 `gate`를 실행. PR을 열거나 push하거나 라벨을 달고 뗄 때 돎
  - base 브랜치의 검사 코드를 빌드해 씀. PR의 커밋은 객체만 받고 풀거나 실행하지 않음
  - 필수 검사로 지정하지 않아 실패해도 병합은 막히지 않음(「승인 절차」의 저장소 설정)

| 코드 | 조건 | 결과 |
|---|---|---|
| `expectation_changed` | `e2e/expect/` 아래 추가, 수정, 삭제 | 위반 |
| `file_removed` | 보호 경로의 파일 삭제(이름 바꾸기 포함) | 위반 |
| `config_changed` | `e2e/playwright.config.ts`, `e2e/tsconfig.json`, npm 설정 파일의 추가, 수정. 의존성 버전만 올려도 위반 | 위반 |
| `helper_changed` | `e2e/tests/`에서 `.spec.ts`가 아닌 파일의 추가, 수정. `fixtures.js`, `tsconfig.json`, `node_modules` 같은 새 파일은 `./fixtures`나 `@playwright/test`를 가림 | 위반 |
| `assertion_changed` | 단언 문장의 줄을 지우거나 바꿈, 단언 문장 안에 줄을 넣음. 주석 처리 포함 | 위반 |
| `soft_assertion` | 새 줄의 `expect.soft`, `expect.configure` | 위반 |
| `disabled_test` | 새 줄의 `skip`, `fixme`, `only`, `fail`. 주석을 풀어 살아난 줄 포함 | 위반 |
| `expect_binding` | `expect`나 `test`를 묶는 줄의 변경. import·export의 문자열 이름(`'expect'`, 이스케이프가 든 이름) 포함. 새 파일이 `e2e/tests/fixtures`에서 이름 그대로 가져오는 import는 허용, `as`로 이름을 바꾸면 위반 | 위반 |
| `assertion_selector` | 행동 문장이 아닌 곳의 선택자 변경, 검증에 쓰는 이름의 선언이나 대입 변경(값 포함) | 위반 |
| `unreadable` | 토큰으로 나누지 못함. HTML 주석 표기, 식별자 이스케이프, `/`가 나눗셈인지 정하지 못하는 자리 포함. TC는 앞이나 뒤의 `status`를 읽지 못함, `*.yaml`이 아닌 파일 | 위반 |
| `case_approved` | `tc/` 파일의 추가, 수정, 삭제에서 앞이나 뒤가 `status: approved` | 위반 |
| `case_draft` | `tc/` 파일의 앞뒤가 모두 `draft`(또는 없음) | 허용, `review`에 표시 |
| `action_selector` | 행동 문장의 선택자만 바뀜 | 허용, `selectors`에 표시 |
| `added` | 새 줄만 있음 | 허용, `review`에 표시 |
| `other` | 그 밖의 기존 줄 변경 | 허용, `review`에 표시 |

- 수리 검사(`guard.CheckRepair`)는 기존 `.spec.ts`의 `action_selector`만 통과. `added`, `other`는 위반, 그 밖의 파일 변경은 `outside_repair`
- 어휘 수준의 검사. 계산된 이름(`test[name]`)으로 만든 skip, `return`이나 조건문으로 단언을 건너뛰는 새 줄은 `added`·`other`로만 보이므로 `review`를 사람이 읽음
- npm 설정 파일은 내용을 해석하지 않고 변경 전체를 위반으로 봄. 의존성을 갱신하는 PR도 아래 「승인 절차」의 대상

### 승인 절차

```sh
assertguard gate --repo <소유자/저장소> --pr <번호> --base <커밋> --head <커밋> [--summary <파일>]
```

1. 단언 변경 PR에서 `gate`가 위반 목록을 출력하고 실패
2. PR 작성자도 head 브랜치에 push한 사람도 아닌 사람이 목록을 확인
3. 그 사람이 `단언-승인` 라벨을 닮. 이미 붙어 있으면 떼고 다시 닮
4. 새 commit을 push하면 앞의 승인은 효력이 없음

- 위반이 없으면 API를 호출하지 않고 통과
- 승인 조건: PR의 현재 head가 `--head`와 같음, 라벨이 있음, 마지막 라벨 이벤트가 `labeled`, 라벨을 단 주체가 GitHub App을 거치지 않은 `User`, PR 작성자도 head 브랜치에 push한 사용자도 아님, 라벨 시각이 마지막 push보다 뒤(같은 초는 불가)
- push한 사용자는 같은 이름 브랜치의 활동 전체에서 찾음. 브랜치를 만들거나 지운 사람, 그 브랜치로 PR을 병합한 사람 포함. 이름을 다시 쓴 브랜치에는 예전 사용자도 남으므로 새 이름의 브랜치에서 PR을 엶
- 다른 브랜치에 push된 commit을 가져온 경우 원래 push한 사람은 찾지 못함. PR의 commit 목록은 사람이 확인
- 종료 코드: 0 통과, 1 승인 없음, 2 인자 오류, 3 확인 실패(git 실패, API 오류, head 불일치, push나 작성자 확인 불가), 4 요약 저장 실패
- 토큰은 `GITHUB_TOKEN`, 주소는 `GITHUB_API_URL`(없으면 `https://api.github.com`). HTTP 상한 10초, 응답 상한 8MiB, 재시도 없음
- 저장소 설정이 따로 필요: 「단언 보호」 필수 검사 지정, Code Owners 리뷰 강제. 설정 전에는 검사가 실패해도 병합 가능
- 라벨을 다는 계정은 PR 작성 계정과 달라야 함. 사람의 개인 토큰으로 단 라벨은 그 사람과 구분되지 않음

## Test Agents와 healer

```sh
go run ./cmd/uiqa report-check --run <실행 id>   # skip, test.fail, 빈 실행이 있으면 1
```

- healer 결과는 선택자 수리 제안으로만 씀. 실행 방법, 정책 예시, 버전 갱신 절차는 `docs/agents.md`

## 권한 경계

원칙: 에이전트(LLM) 프로세스는 변경 권한 토큰을 갖지 않고 bot-guard 샌드박스 안에서만 실행한다. 이 저장소에는 bot-approval로 보내는 변경 동작이 없다.

| 프로세스 | 모델 | 갖는 토큰 | 들어오는 신뢰할 수 없는 입력 |
|---|---|---|---|
| Playwright 테스트 실행 | 없음 | 없음 | 웹 페이지 |
| Test Agents(planner, generator, healer) | 있음 | 모델 자격 증명만. GitHub 토큰 없음. bot-guard 샌드박스(쓰기는 `e2e/` 작업 사본, 네트워크는 데모 주소와 모델 API) | 웹 페이지 내용, 접근성 트리, 테스트 출력 |
| `assertguard`, `judge`, `triage` | 없음(규칙 코드) | CI 기본 `contents: read` | git diff, 서버 로그 |
| 전용 워커(`worker/`) | 없음 | GitHub 토큰과 모델 키 없음. Temporal 페이로드 코덱 키, Temporal 클라이언트 인증서, `slot_renew` 실행만 되는 DB 계정. `uiqa`와 브라우저에는 넘기지 않음 | 이벤트 본문, 웹 페이지 |
| 가상 고객 실행기 | 있음(로컬 모델만) | 없음. 샌드박스 네트워크는 로컬 모델과 데모 주소만 | 웹 페이지 |

- 에이전트의 변경은 작업 사본의 diff로만 나오고 PR은 사람이 올린다. 단언 변경은 `assertguard`와 사람 라벨을 거친다

## 다른 저장소와 연결

- `bot-record`: TC 실행마다 `record.Span`을 남긴다(「실행 기록」). 가상 고객 실행은 `bot.data_scope=customer`로 남기고, 기록 검사가 외부 모델 사용을 거부한다
- `bot-approval`: 쓰지 않는다. TC 승인과 단언 변경 승인은 사람이 GitHub PR 라벨(`단언-승인`), 리뷰, CODEOWNERS로 처리한다
- `bot-runtime`: 봇 정의 `bots/ui-qa/bot.yaml`을 등록한다. 대사 기대 목록은 bot-runtime#30이 정의에서 만든다
- `bot-guard`: Test Agents와 가상 고객 실행기를 가두는 샌드박스 런처

## 검증

```sh
gofmt -l .
go vet ./...
golangci-lint run ./...
go test -race ./...
```

화면 테스트는 위 「화면 테스트」의 `npm ci --ignore-scripts`, `npx tsc --noEmit`, `uiqa tc lint`, `uiqa run`. 전용 워커는 「전용 워커」의 확인 명령.

## 확인한 것과 못 한 것

- 확인한 것(버전 갱신 절차): 저장소 사본에서 `@playwright/test`를 1.66.1에서 1.66.0으로 바꾸고 `npm install --ignore-scripts`를 돌리면 `package-lock.json`이 갱신되고 `init-agents`, `agentdefs`가 통과(macOS arm64, Node 22.17.0, npm 11.5.2, #90)
- 못 한 것(설치 명령 검사): 문서는 npm의 설치 명령만 검사함. `yarn`, `pnpm`, `bun`의 문서 속 명령과 npm의 축약 입력(`npm upd` 등)은 찾지 않음
- 확인한 것(화면의 오류): 데모 첫 화면에 오류를 넣은 실행 파일과 원래 실행 파일을 Playwright 1.66.1과 Chromium으로 돌림. seed는 둘 다 통과하고 `--page-errors`는 앞의 것에만 `page_error`를 붙임(macOS arm64). 고정 자료는 실제 trace의 줄에서 로컬 경로를 뺀 것
- 못 한 것(화면의 오류): 테스트가 끝나는 순간에 난 오류가 trace에 빠짐없이 남는지
- 확인한 것(healer 제한): Playwright 1.66.1 보고서의 skip·`test.fail`·`forbidOnly`·재시도 검사, 가짜 Agent·Tester를 쓴 `heal.Propose`의 `proposed`·`rejected` 경로(`go test -race ./...`, macOS arm64)
- 확인한 것(heal 재실행 대상): 선택자만 바꾸는 가짜 런처와 실제 Playwright 1.66.1로 `uiqa heal` 실행. 제목의 대소문자나 태그만 다른 테스트가 있으면 아무 테스트도 실행하지 않고 3, 없으면 `proposed`(macOS arm64, 저장소 밖 임시 스크립트)
- 못 한 것(healer): 실제 모델의 healer 실행, bot-guard 샌드박스 안 실행(bot-guard#15), `uiqa heal`을 실제 런처와 이어 끝까지 돌리기
- 확인한 것: 데모 API 응답과 로그 형식(`go test -race ./...`, macOS arm64와 CI ubuntu), Chromium에서 담기, 장바구니, 주문 제출 흐름(저장소 밖 임시 스크립트로 한 번)
- 확인한 것(단언 보호): `guard/testdata/`의 사례와 git 저장소 테스트(`go test -race ./...`, macOS arm64), seed 테스트 사본의 단언 삭제가 위반으로 나옴. 저장소 밖 사본에서 npm 설정 파일로 `@playwright/test`를 가리면 틀린 seed 단언이 통과하고(Playwright 1.66.1, npm 11.19.0) `check`는 `config_changed`로 1(#55). `e2e/binding.gyp`로 `@playwright/test`를 덮어쓰면 `npm ci` 뒤 틀린 seed 단언이 통과하고, `npm ci --ignore-scripts` 뒤에는 실패함(Playwright 1.66.1, npm 11.5.2, Node 22.17.0). `check`는 `config_changed`로 1(#74)
- `/`를 정하지 못하는 자리: 값 뒤의 줄 첫머리, `>`, 점 없는 `of`, `as` 뒤의 예약어 타입, 같은 줄의 `}` 다음. 같은 줄로 옮기거나 괄호로 감싸면 읽힘
- 확인한 것(승인 확인): `httptest`로 흉내 낸 API 응답(`go test -race ./...`, macOS arm64)
- 확인한 것(단언 보호 워크플로): `assertguard.yml`에 적힌 명령을 고정 git 저장소의 clone과 흉내 낸 API로 실행하면 seed의 단언을 지운 PR은 1, 문서만 바꾼 PR은 0(`go test -race ./...`, macOS arm64). actionlint 1.7.12, zizmor 1.33.1 통과
- 못 한 것(승인 확인): 실제 PR에서의 `gate` 실행, `contents: read` 토큰으로 PR·라벨 이벤트·저장소 활동 읽기(인증 없는 요청은 셋 다 200), 필수 검사와 Code Owners 설정
- 못 한 것(단언 보호): TypeScript 전체 문법. `/` 판별은 앞 토큰으로만 하므로 다르게 읽는 자리가 더 남아 있을 수 있음(`void {}` 다음 줄의 `/`는 `tsc` 타입 오류에만 걸림). 실제 모델이 낸 결과에 대한 수리 검사
- 확인한 것(화면 테스트): macOS arm64(Node 24.21.0)에서 seed 테스트 통과, `x-test-id`가 화면 이동, 페이지 안 `fetch`, `request` fixture 요청의 서버 로그에 남음
- 확인한 것(서버 로그 판정): 로그·기대값·화면 fixture와 데모 처리기가 쓴 로그의 판정(`go test -race ./...`, macOS arm64), seed 실행의 `demo-open`이 `needs_check`(`no_expectation`). 저장소 밖 사본에서 실제 Playwright 화면 첨부가 `no_baseline`, 같은 실행 방식의 두 번째 화면이 `pass`
- 못 한 것(서버 로그 판정): 실제 서비스에서 로그가 늦게 도착하는 경우, ubuntu 러너에서 같은 화면을 두 번 찍을 때의 픽셀 차이, 사람이 정한 기대값과 기준 화면(#14), 실제 승인 TC의 기대값으로 내는 `not_in_report`
- 확인한 것(실행 기록): span의 `Validate` 통과와 명령의 종료 코드(`go test -race ./...`, macOS arm64), seed 실행의 `record`가 `needs_check` span 한 줄을 남김
- 못 한 것(실행 기록): 대사 불일치 0건. CI가 남긴 span을 모으는 곳이 아직 없음
- 확인한 것(증거 보관): fixture 테스트(`go test -race ./...`, macOS arm64), seed 실행의 `demo-open/` 폴더 생성
- 못 한 것(증거 보관): 14일 뒤 artifact의 실제 삭제(설정값만 확인)
- 못 한 것: seed와 `demo-shop.spec.ts` 단언의 사람 확인(#14), 실제 서비스의 로그 형식. 폴더 표의 `계획` 항목은 코드가 없어 검증을 돌리지 못함
- 확인한 것(TC 초안): 가짜 `Model`과 손으로 만든 합성 응답(`draft/testdata/synthetic-demo-shop.json`)으로 검사, 파일 쓰기, span, 종료 코드(`go test -race ./...`, macOS arm64)
- 못 한 것(TC 초안): 실제 모델 호출. 초안의 품질과 비용, 문서와 앱의 차이를 모델이 찾는 비율, 지시문이 형식을 지키게 하는지.
- 확인한 것(TC 선택): 가짜 `npx`와 fixture로 검사·선택·종료 코드(`go test -race ./...`, macOS arm64), 승인된 TC가 0개인 저장소에서 `uiqa run --seed-when-empty`가 실제 Playwright로 seed만 실행, 저장소 밖 사본에서 describe·태그·정규식 문자가 든 제목의 승인 TC를 실제로 골라 실행, 이름 없는 describe 안의 승인 TC도 골라 실행(macOS arm64, #46)
- 확인한 것(데모 상점 TC): 저장소 밖 사본에서 초안 5건을 `approved`로 바꾸고 임시 기대값을 넣으면 `uiqa run`이 5개를 모두 골라 통과(macOS arm64, Node 24.21.0, #48)
- 못 한 것(TC 선택): 승인된 TC의 CI 실행(#14 뒤). 그 전까지 CI는 seed만 실행하고 `demo-shop.spec.ts`는 타입 검사와 TC id 대조만 함. `case_approved`는 「단언 보호」 워크플로가 PR에서 검사함
- 확인한 것(실패 분류): `report/testdata/errors.json`(실제 Playwright 1.66.1 실패 보고서)의 후보, fixture로 확정 파일 검사와 주간 분포(`go test -race ./...`, macOS arm64). 저장소 밖 사본에서 seed 제목 단언을 틀리게 바꿔 `run`, `judge`, `rerun`, `triage classify`를 돌리면 `demo-open`이 `unclassified`, 다시 실행은 `fail`
- 못 한 것(실패 분류): 후보가 맞는 비율(확정이 쌓여야 비교 가능), ubuntu 러너의 오류 문구, 실패가 있는 CI 실행의 다시 실행과 두 번째 `record`
- 확인한 것(기대값 뒤집기): fixture 테스트(`go test -race ./...`, macOS arm64), 시험 묶음의 실제 Playwright 실행에서 28개를 뒤집어 27개를 잡음(`docs/measurements/mutation.md`)
- 못 한 것(기대값 뒤집기): 승인된 TC의 결과(#14 뒤). 기대값에 적지 않은 이벤트는 이 측정으로 찾지 못함
- 확인한 것(spec 단언 뒤집기): 데모 TC 6개의 단언 값 19개를 실제 Chromium에서 뒤집어 모두 잡음(`docs/measurements/mutation-spec.md`). 약한 단언을 넣은 시험 묶음에서 살아남음, 불리지 않음, 다른 이유의 실패를 가름(`UIQA_BROWSER=1`, macOS arm64, #12)
- 못 한 것(spec 단언 뒤집기): ubuntu 러너와 CI 실행. 감싼 `expect`의 테스트는 CI에서 건너뜀. 엉뚱한 요소를 보는 단언은 찾지 못함
- 확인한 것(환경 버그 추적): 합성 고정 자료에서 같은 증상의 TC 3개가 초안 하나로 묶임, `undecidable`인 실패가 들어감, 고친 뒤 다시 난 버그가 주간 보고와 초안에 나옴(`go test -race ./...`, macOS arm64)
- 못 한 것(환경 버그 추적): 실제 실행의 환경 실패로 묶음이 맞는지. 승인된 TC가 0개라 자료가 없음
- 확인한 것(주간 보고): 합성 고정 자료의 집계와 보고, 자료가 없거나 모자란 주의 「자료 없음」, 명령의 종료 코드(`go test -race ./...`, macOS arm64). seed 실행의 CI artifact를 `gh run download`의 `-p`(맞는 artifact 1개), 전체(2개), `-n`으로 받은 세 폴더 모양을 `triage report`가 읽음
- 못 한 것(주간 보고): 실제 1주 보고(`selection.json`을 남기는 실행이 한 주 쌓이고 사람이 원인을 확정해야 함). 「사람이 찾은 사용성 문제 수」는 이 저장소에 자료가 없어 넣지 않음
- 확인한 것(이슈 초안): 합성 고정 자료의 초안과 종료 코드, 파라미터와 `create_issue` 정의 사본의 대조, 흉내 낸 제안 API로 권한 밖 거부와 다시 보내도 제안 하나(`go test -race ./...`, macOS arm64, #19)
- 못 한 것(이슈 초안): 실제 온톨로지에 제안하기, 실제 게시와 readback, 도입 전후 추가 질문 수, `gh run download`로 받은 실제 CI 실행의 초안, `Scan`에 없는 모양의 비밀값
- 확인한 것(가상 고객): 정해진 답을 주는 가짜 모델로 실행기와 기록, 외부 제공자·주소·커밋하지 않은 기준의 거부(`go test -race ./...`), 실제 Chromium으로 데모 주문까지의 조작과 데모 밖 주소 차단(`VU_BROWSER=1`, macOS arm64)
- 확인한 것(실제 신호 대조): 합성 고정 세션의 rage click 경계(3번, 4번, 정확히 1초), 이탈, 겹침률, 깔때기 차이와 기준별 표시(`go test -race ./...`), 실제 Chromium에서 모은 클릭에 입력한 이름이 없음(`VU_BROWSER=1`), 수집을 켠 데모에서도 `demo-shop.spec.ts` 통과(macOS arm64, #17)
- 못 한 것(실제 신호 대조): 사전 기준 대비 보고 1회. 채택 기준(#15)과 가상 고객의 실행 결과가 없음. 실제 고객의 신호는 다루지 않음
- 못 한 것(가상 고객): 실제 로컬 모델의 실행과 답의 품질, bot-guard 샌드박스 안 실행. 채택 기준(#15)이 없어 `vu run`은 결과를 내지 않음
- 확인한 것(동시 실행 수 실험): 가짜 `kind`·`docker`와 흉내 낸 쿠버네티스 API로 조건 10개의 순서·동시 실행 수·이미지 조건, 멈춘 단계의 구분, 만든 것만 지우기(`go test -race ./...`, macOS arm64, #65)
- 못 한 것(동시 실행 수 실험): 본 측정과 보고서. 이번에 옮긴 뒤로는 실제 kind에서 돌리지 않음
- 확인한 것(전용 워커): 골든 벡터 전체와 단위 테스트(`npm test`, macOS arm64, Node 24.21.0). 실제 워커 프로세스를 Temporal 개발 서버 1.32.3, PostgreSQL 18, Chromium에 붙여 작업 하나, 60초보다 긴 실행, 자리를 잃은 뒤 다시 부르기, 취소, 시간 상한, 워커 재시작을 실행(`npm run integration`, 확인용 워크플로). `slot_renew`만 되는 DB 계정으로 접속. 돌려준 기록이 bot-record의 `Validate`를 통과
- 못 한 것(전용 워커): bot-runtime의 Go 워크플로와 이은 실행과 대사, mTLS와 `verify-full` 접속, Linux 컨테이너에서 브라우저 끝내기, 승인된 TC의 실행(#14 뒤). `max_tokens`가 0보다 커도 모델을 부르지 않음
