package virtualusers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/ui-qa/draft"
)

// fakeModel은 정해진 답을 차례로 준다.
type fakeModel struct {
	answers []string
	err     error
	inputs  []string
}

func (m *fakeModel) Generate(_ context.Context, req draft.Request) (draft.Response, error) {
	m.inputs = append(m.inputs, req.User)
	if len(m.answers) == 0 {
		return draft.Response{}, m.err
	}
	text := m.answers[0]
	m.answers = m.answers[1:]
	return draft.Response{Text: text, ResponseModel: "small-q4", InputTokens: 10, OutputTokens: 2}, nil
}

// fakeShop은 데모 상점과 같은 이름의 화면 셋이다.
type fakeShop struct {
	path     string
	history  []string
	commands []Command
	fail     string // 이 op에서 실패함
}

var pages = map[string][]Element{
	"/":         {{0, "button", "연필 담기", false}, {1, "link", "장바구니", false}},
	"/cart":     {{0, "link", "주문하기", false}, {1, "link", "상품 목록", false}},
	"/checkout": {{0, "textbox", "받는 사람", false}, {1, "button", "주문 제출", false}},
}

func (s *fakeShop) Do(_ context.Context, c Command) (Screen, error) {
	s.commands = append(s.commands, c)
	if c.Op == s.fail {
		return Screen{}, errors.New("끊김")
	}
	switch c.Op {
	case "open":
		s.path = "/"
	case "click":
		links := map[string]string{"장바구니": "/cart", "주문하기": "/checkout", "상품 목록": "/"}
		if to, ok := links[pages[s.path][c.Target].Name]; ok {
			s.history = append(s.history, s.path)
			s.path = to
		}
	case "back":
		s.path = s.history[len(s.history)-1]
		s.history = s.history[:len(s.history)-1]
	}
	return Screen{Path: s.path, Elements: pages[s.path]}, nil
}

func click(target int, reason string) string {
	return fmt.Sprintf(`{"action":"click","target":%d,"reason":%q}`, target, reason)
}

// clock은 부를 때마다 1초씩 간다.
func clock() func() time.Time {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return func() time.Time {
		now = now.Add(time.Second)
		return now
	}
}

var buyer = Persona{ID: "buyer", Who: "처음 온 사람", Goal: "연필을 산다", MaxSteps: 20}

func TestRunRecordsSteps(t *testing.T) {
	model := &fakeModel{answers: []string{
		click(0, "연필을 담는다"),
		click(0, "반응이 없어 다시 누른다"),
		click(1, "장바구니를 본다"),
		click(0, "주문하러 간다"),
		`{"action":"back","reason":"합계를 다시 본다"}`,
		click(0, "주문하러 간다"),
		`{"action":"fill","target":0,"text":"김가상","reason":"김가상으로 받는다"}`,
		click(1, "주문한다"),
		`{"action":"done","reason":"김가상 앞으로 주문했다"}`,
	}}
	shop := &fakeShop{}
	rec, err := Run(t.Context(), buyer, model, shop, Record{RunID: "r1", Provider: "ollama"}, clock())
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != ClaimedDone || rec.TestID != "r1.buyer.0" || !rec.Hypothesis || rec.PromptVersion != PromptVersion() ||
		rec.InputTokens != 90 || rec.OutputTokens != 18 || rec.ResponseModel != "small-q4" {
		t.Errorf("기록 %+v", rec)
	}
	var got []string
	for i, s := range rec.Steps {
		if s.Step != i+1 || s.At.Before(rec.StartedAt) || s.At.After(rec.EndedAt) || i > 0 && !s.At.After(rec.Steps[i-1].At) {
			t.Errorf("단계 %d의 번호나 시각 %+v", i+1, s)
		}
		target := "-"
		if s.Target != nil {
			target = s.Target.Role + ":" + s.Target.Name
		}
		got = append(got, fmt.Sprintf("%s %s %s → %s | %s | 반복 %d 되돌아감 %v", s.Path, s.Action, target, s.PathAfter, s.Reason, s.RepeatClick, s.Returned))
	}
	want := []string{
		"/ click button:연필 담기 → / | 연필을 담는다 | 반복 1 되돌아감 false",
		"/ click button:연필 담기 → / | 반응이 없어 다시 누른다 | 반복 2 되돌아감 false",
		"/ click link:장바구니 → /cart | 장바구니를 본다 | 반복 1 되돌아감 false",
		"/cart click link:주문하기 → /checkout | 주문하러 간다 | 반복 1 되돌아감 false",
		"/checkout back - → /cart | 합계를 다시 본다 | 반복 0 되돌아감 true",
		"/cart click link:주문하기 → /checkout | 주문하러 간다 | 반복 1 되돌아감 true",
		"/checkout fill textbox:받는 사람 → /checkout | [가림]으로 받는다 | 반복 0 되돌아감 false",
		"/checkout click button:주문 제출 → /checkout | 주문한다 | 반복 1 되돌아감 false",
		"/checkout done - → /checkout | [가림] 앞으로 주문했다 | 반복 0 되돌아감 false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("단계\n%s\n기대\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if c := shop.commands[7]; c != (Command{Op: "fill", Target: 0, Text: "김가상"}) {
		t.Errorf("브라우저에 넘긴 fill %+v", c)
	}
	data, err := json.Marshal(rec)
	if err != nil || strings.Contains(string(data), "김가상") {
		t.Errorf("쓴 글이 기록에 남음: %s, %v", data, err)
	}
	// 모델은 사람, 지금 화면, 지난 행동을 받는다.
	var in struct {
		Persona map[string]string
		Screen  Screen
		History []struct{ Action, Reason string }
	}
	if err := json.Unmarshal([]byte(model.inputs[3]), &in); err != nil {
		t.Fatal(err)
	}
	if in.Persona["goal"] != buyer.Goal || in.Screen.Path != "/cart" || len(in.History) != 3 || in.History[2].Reason != "장바구니를 본다" {
		t.Errorf("모델 입력 %s", model.inputs[3])
	}
}

func TestRunStops(t *testing.T) {
	broken := errors.New("모델이 답하지 않음")
	for name, c := range map[string]struct {
		answers []string
		err     error
		fail    string
		want    Outcome
		steps   int
		failed  bool
		status  string
	}{
		"give_up":    {[]string{click(0, "a"), `{"action":"give_up","reason":"지쳤다"}`}, nil, "", GaveUp, 2, false, "success"},
		"step_limit": {[]string{click(0, "a"), click(0, "b"), click(0, "c"), click(0, "d")}, nil, "", StepLimit, 3, false, "success"},
		"model":      {[]string{click(0, "a")}, broken, "", ModelError, 1, true, "failure"},
		"timeout":    {[]string{click(0, "a")}, fmt.Errorf("모델: %w", context.DeadlineExceeded), "", TimedOut, 1, true, "timeout"},
		"browser":    {[]string{click(0, "a")}, nil, "click", BrowserError, 1, true, "failure"},
		"open":       {nil, nil, "open", BrowserError, 0, true, "failure"},
		"prose":      {[]string{"장바구니를 누를게요"}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"trailing":   {[]string{click(0, "a") + " 끝"}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"unknown":    {[]string{`{"action":"goto","reason":"a"}`}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"extra":      {[]string{`{"action":"done","reason":"a","url":"http://x"}`}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"no_target":  {[]string{`{"action":"click","reason":"a"}`}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"far_target": {[]string{click(2, "a")}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"negative":   {[]string{click(-1, "a")}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"no_reason":  {[]string{click(0, " ")}, nil, "", InvalidAnswer, 0, true, "undecidable"},
		"fill_link":  {[]string{`{"action":"fill","target":1,"text":"x","reason":"a"}`}, nil, "", InvalidAnswer, 0, true, "undecidable"},
	} {
		t.Run(name, func(t *testing.T) {
			p := buyer
			p.MaxSteps = 3
			rec, err := Run(t.Context(), p, &fakeModel{answers: c.answers, err: c.err}, &fakeShop{fail: c.fail},
				Record{RunID: "r1", BotVersion: "abc", Provider: "ollama", RequestModel: "small"}, clock())
			if rec.Outcome != c.want || len(rec.Steps) != c.steps || (err != nil) != c.failed || rec.EndedAt.IsZero() {
				t.Errorf("%s, 단계 %d개, %v", rec.Outcome, len(rec.Steps), err)
			}
			span, err := rec.Span("out/x.json")
			if err != nil || span["bot.execution_status"] != c.status || span["bot.uiqa.reason"] != string(c.want) {
				t.Errorf("span %v, %v", span, err)
			}
		})
	}
}

func TestSpan(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	rec := Record{
		RunID: "r1", Persona: "buyer", BotVersion: "abc", PromptVersion: "0123456789ab", Provider: "ollama", RequestModel: "small",
		StartedAt: start, EndedAt: start.Add(time.Second), Outcome: GaveUp,
		Steps: []Step{{Reason: "화면의 글"}},
	}
	span, err := rec.Span("out/x.json")
	if err != nil {
		t.Fatal(err)
	}
	if span["bot.data_scope"] != "customer" || span["gen_ai.provider.name"] != "ollama" || span["bot.output_ref"] != "out/x.json" ||
		span["bot.task_key"] != "ui-qa/virtual-users/r1/buyer" || span["bot.latency_ms"] != int64(1000) {
		t.Errorf("span %v", span)
	}
	if strings.Contains(fmt.Sprint(span), "화면의 글") {
		t.Errorf("span에 이유가 들어감 %v", span)
	}
	rec.Provider = "openai"
	if span, err := rec.Span("out/x.json"); err == nil {
		t.Errorf("외부 제공자의 기록이 통과함 %v", span)
	}
}
