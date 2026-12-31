# 가상 고객

이슈 #16, #17. 로컬 모델이 흉내 낸 사람으로 데모 상점을 써 보고 단계를 기록한 뒤 실제 신호와 견줌

- 결과는 가설. 실제 신호와 사전 기준만큼 겹칠 때만 씀(「실제 신호와 대조」)
- 고객 화면을 읽는 실험이라 모델은 이 기계의 것만 씀

## 지금 상태

- 장치는 있음. 실제 모델로 실행하거나 대조 보고를 낸 적 없음
- 채택 기준(#15)을 사람이 정해 `criteria.md`로 커밋하기 전에는 `vu run`이 종료 코드 2로 끝남
- bot-guard 샌드박스 안에서는 아직 실행되지 않음(「한계」)

## 실행

저장소 루트에서 실행. `e2e/`에서 `npm ci --ignore-scripts`와 `npx playwright install chromium`을 먼저 함

```sh
go run ./cmd/demo --addr 127.0.0.1:20930 --log out/virtual-users/<실행 id>.server.jsonl   # 다른 터미널
go build -o out/vu ./experiments/virtual-users/cmd/vu
out/vu run --run <실행 id> --provider ollama --model <이름> \
  --model-addr 127.0.0.1:11434 --demo-addr 127.0.0.1:20930
```

- `personas.yaml`의 가상 고객을 차례로 한 번씩 실행. `--persona <id>`는 하나만
- 모델 서버는 OpenAI 호환 `/v1/chat/completions`. 단계마다 한 번 부르고 도구를 넘기지 않음
- 커밋하지 않은 변경이 있거나 같은 실행 id의 결과가 있으면 거부

| 종료 코드 | 뜻 |
|---|---|
| 0 | 모든 가상 고객이 `claimed_done`, `gave_up`, `step_limit` 가운데 하나로 끝남 |
| 1 | 실행이나 보고 실패. 실행은 그때까지의 단계가 기록에 남음 |
| 2 | 사용법 오류, 외부 모델 설정, 기준 문서 없음(`run`) |

## 외부로 나가지 않게 하는 것

| 막는 것 | 방법 |
|---|---|
| 외부 제공자 | `--provider`는 `llama_cpp`, `lm_studio`, `ollama`, `vllm`만 |
| Ollama 클라우드 모델 | 이름이 `-cloud`나 `:cloud`로 끝나면 거부. 로컬 서버가 입력을 밖으로 넘기는 모델 |
| 다른 주소의 모델 | `--model-addr`는 `127.0.0.1:<포트>`만. `localhost`도 거부. 다른 주소로 보내는 응답(redirect)을 따르지 않고 환경 변수의 프록시를 쓰지 않음 |
| 데모 밖 화면 | `--demo-addr`는 `127.0.0.1:<포트>`만. 브라우저는 그 주소만 바로 열고 나머지 요청은 듣는 곳이 없는 프록시로 보내 실패 |
| 외부 제공자의 기록 | span은 `bot.data_scope=customer`. 위 목록 밖의 제공자면 `Validate`가 거부 |

127.0.0.1의 서버가 다시 밖으로 넘기는 것(터널, 중계 서버, 이름을 바꾼 클라우드 모델)은 알 수 없음

## 기록

`out/virtual-users/<실행 id>/`에 가상 고객마다 `<id>.json` 하나와 `spans.jsonl`

| 필드 | 뜻 |
|---|---|
| `outcome` | 끝난 까닭. `claimed_done`은 모델의 말이고 목표를 이뤘다는 판정이 아님 |
| `test_id` | 데모 서버 로그의 `test_id`. 주문이 실제로 됐는지는 이 값으로 서버 로그에서 봄 |
| `criteria` | 실행 전에 커밋한 `criteria.md`의 git blob |
| `hypothesis` | 늘 `true` |
| `steps[].at`, `path`, `path_after` | 행동을 시작한 시각, 행동 전과 뒤의 화면 |
| `steps[].action`, `target`, `reason` | 행동, 요소의 종류와 이름, 모델이 말한 이유 |
| `steps[].repeat_click` | 같은 화면의 같은 요소를 잇달아 누른 횟수. 처음이 1, 누른 것이 아니면 0 |
| `steps[].returned` | 전에 본 다른 화면으로 돌아감. 뒤로 가기와 링크 모두 |

- `fill`에 쓴 글은 남기지 않음. 이유와 요소 이름에 옮겨 적은 것도 `[가림]`으로 바꿈

## 실제 신호와 대조

실제 쪽은 클릭 수집을 켠 데모에서 합성 사용자 세션으로 모음. 가상 고객을 실행한 데모와 따로 띄움

```sh
go run ./cmd/demo --addr 127.0.0.1:20931 --log out/signals/<이름>.server.jsonl --clicks out/signals/<이름>.clicks.jsonl
out/vu report --run <실행 id> --virtual-log out/virtual-users/<실행 id>.server.jsonl \
  --clicks out/signals/<이름>.clicks.jsonl --log out/signals/<이름>.server.jsonl
```

`out/virtual-users/<실행 id>/report.md`에 쓰고 표준 출력에도 냄. 이미 있으면 덮지 않음. 기준에 못 미쳐도 보고를 썼으면 종료 코드 0

| 신호 | 실제 세션 | 가상 고객 |
|---|---|---|
| 반복 클릭 | 같은 화면의 같은 요소를 1초 안에 3번 넘게 누름(rage click). 정확히 1초도 포함 | `repeat_click`이 3을 넘음. 단계 사이에 모델의 응답 시간이 있어 1초는 보지 않음 |
| 이탈 | 서버 로그에 `order.submitted`가 없는 세션의 마지막 화면 | 같음 |
| 깔때기 | 서버 로그에서 단계(상품 담기, 장바구니 화면, 주문 화면, 주문 완료)에 이른 세션의 비율 | 같음 |

- 겹침률 = 양쪽에 다 있는 자리 / 가상 고객이 헤맨 자리. 자리는 반복 클릭이면 요소, 이탈이면 화면
- 되돌아감(`returned`)은 겹침률에 넣지 않음. 실제 쪽에 견줄 신호가 없음
- 클릭 기록과 서버 로그의 세션이 다르거나, 실제 쪽에 가상 고객의 세션이 섞여 있으면 거부

### 채택 기준

`criteria.md`에 아래 두 값을 적은 yaml 블록 하나를 둠. 값은 사람이 정함(#15). 지금은 파일이 없음

```yaml
min_overlap:       # 겹침률이 이 값 이상. 0~1
max_funnel_diff:   # 깔때기 단계마다 비율의 차이가 이 값 이하. 0~1
```

| 보고의 맨 앞 | 언제 |
|---|---|
| 사전 기준 충족 | 두 값을 모두 채움 |
| 결과는 가설 - 기준 미달 | 하나라도 못 미침 |
| 결과는 가설 - 판정 안 함 | 기준 문서나 값이 없음, 가상 고객이 헤맨 자리가 없음, 실행하지 않았거나 중간에 멈춘 가상 고객이 있음 |

- 기준은 기록의 `criteria`(실행 전에 커밋한 blob)로 읽음. 결과를 본 뒤 `criteria.md`를 바꿔도 판정은 그대로

## 한계

- 실제 쪽도 합성 세션. 세션을 만든 사람이 겹침률을 정하는 셈이라 실제 고객의 행동과 맞는지는 알 수 없음
- 이탈은 화면 단위. 세션이 많으면 거의 모든 화면에 이탈이 있어 겹침률이 저절로 높아짐
- 요소가 아닌 곳을 누른 것은 화면마다 한 자리로 셈
- 샌드박스: bot-guard의 샌드박스는 127.0.0.1도 자기 프록시(`HTTP_PROXY`)로만 열어 줌. `vu`와 브라우저는 프록시를 쓰지 않아 그 안에서는 접속에 실패함. 프록시를 받아들이면 127.0.0.1만 허용한다는 뜻이 프록시 쪽 기계에 달리므로 방식을 사람이 정한 뒤에 넣음
- 단계 사이에 모델의 응답 시간이 들어가므로 `at`의 간격은 사람의 클릭 간격이 아님. 1초 안의 반복 클릭(rage click)은 가상 고객의 기록에 나오지 않음. 대신 `repeat_click`을 씀
- 누른 뒤 0.3초와 화면 이동을 기다림. 그보다 늦게 바뀌는 화면은 다음 단계에서 보임
- 새 창, 내려받기, iframe 안의 요소, 스크롤은 다루지 않음
- 모델이 형식에 맞지 않게 답하면 다시 묻지 않고 `invalid_answer`로 끝냄

## 테스트

```sh
go test ./experiments/virtual-users/...
VU_BROWSER=1 go test -run Chromium ./experiments/virtual-users   # 실제 브라우저와 데모, 클릭 수집. CI의 e2e job
```
