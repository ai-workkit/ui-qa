package virtualusers

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ai-workkit/bot-record/record"

	"github.com/ai-workkit/ui-qa/draft"
)

const maxOutputTokens = 512

//go:embed prompt.md
var prompt string

// Outcome은 실행이 끝난 까닭이다. 목표를 정말 이뤘는지는 서버 로그의 test_id로 따로 본다.
type Outcome string

// 앞의 셋은 끝까지 간 실행이고 나머지는 중간에 멈춘 실행이다.
const (
	ClaimedDone   Outcome = "claimed_done" // 모델이 목표를 이뤘다고 답함
	GaveUp        Outcome = "gave_up"
	StepLimit     Outcome = "step_limit"
	InvalidAnswer Outcome = "invalid_answer"
	ModelError    Outcome = "model_error"
	BrowserError  Outcome = "browser_error"
	TimedOut      Outcome = "timeout"
)

// Target은 누르거나 글을 쓴 요소다.
type Target struct {
	Role string `json:"role"`
	Name string `json:"name"`
}

// Step은 행동 하나다. fill에 쓴 글은 남기지 않는다.
type Step struct {
	Step      int       `json:"step"` // 1부터
	At        time.Time `json:"at"`   // 행동을 시작한 시각
	Path      string    `json:"path"`
	Action    string    `json:"action"`
	Target    *Target   `json:"target,omitempty"`
	Reason    string    `json:"reason"`
	PathAfter string    `json:"path_after"`
	// RepeatClick은 같은 화면의 같은 요소를 잇달아 누른 횟수다. click이 아니면 0이다.
	RepeatClick int `json:"repeat_click"`
	// Returned는 전에 본 다른 화면으로 돌아간 것이다. 링크로 가도 같다.
	Returned bool `json:"returned"`
}

// Record는 가상 고객 한 명의 실행 기록이다.
type Record struct {
	Version       int       `json:"version"`
	Hypothesis    bool      `json:"hypothesis"` // 늘 true. 실제 신호와 겹치는지 확인하기 전의 가설이다
	RunID         string    `json:"run_id"`
	Persona       string    `json:"persona"`
	TestID        string    `json:"test_id"` // 데모 서버 로그의 test_id
	BotVersion    string    `json:"bot_version"`
	PromptVersion string    `json:"prompt_version"`
	Criteria      string    `json:"criteria"` // 실행 전에 커밋한 criteria.md의 blob
	Provider      string    `json:"provider"`
	RequestModel  string    `json:"request_model"`
	ResponseModel string    `json:"response_model"`
	InputTokens   int64     `json:"input_tokens"`
	OutputTokens  int64     `json:"output_tokens"`
	StartedAt     time.Time `json:"started_at"`
	EndedAt       time.Time `json:"ended_at"`
	Outcome       Outcome   `json:"outcome"`
	Steps         []Step    `json:"steps"`
}

// PromptVersion은 지시문의 해시다.
func PromptVersion() string {
	sum := sha256.Sum256([]byte(prompt))
	return hex.EncodeToString(sum[:])[:12]
}

// TestID는 데모 서버 로그에서 이 실행을 찾는 값이다.
func TestID(runID, persona string) string { return runID + "." + persona + ".0" }

type answer struct {
	Action string `json:"action"`
	Target *int   `json:"target"`
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// parseAnswer는 모델의 답을 읽고 화면에서 할 수 있는 행동인지 본다.
func parseAnswer(res draft.Response, elements []Element) (a answer, target *Target, err error) {
	if res.Truncated {
		return a, nil, errors.New("잘린 답")
	}
	dec := json.NewDecoder(strings.NewReader(res.Text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return a, nil, errors.New("JSON 뒤에 다른 글이 있음")
	}
	if strings.TrimSpace(a.Reason) == "" {
		return a, nil, errors.New("reason이 비어 있음")
	}
	switch a.Action {
	case "click", "fill":
		if a.Target == nil || *a.Target < 0 || *a.Target >= len(elements) {
			return a, nil, errors.New("target이 화면에 없음")
		}
		e := elements[*a.Target]
		if a.Action == "fill" && (e.Role != "textbox" || a.Text == "") {
			return a, nil, errors.New("fill은 textbox에 빈 글이 아닌 것만 씀")
		}
		return a, &Target{e.Role, e.Name}, nil
	case "back", "done", "give_up":
		return a, nil, nil
	}
	return a, nil, fmt.Errorf("모르는 action %q", a.Action)
}

// Run은 p가 되어 화면을 조작한다. rec에는 Steps, 사용량, 시각, Outcome을 채운다.
// 중간에 멈춰도 그때까지의 단계를 돌려준다.
func Run(ctx context.Context, p Persona, model draft.Model, browser Browser, rec Record, now func() time.Time) (Record, error) {
	rec.Version, rec.Hypothesis, rec.Persona = 1, true, p.ID
	rec.PromptVersion, rec.TestID = PromptVersion(), TestID(rec.RunID, p.ID)
	rec.StartedAt, rec.Steps = now().UTC(), []Step{}
	stop := func(o Outcome, err error) (Record, error) {
		if errors.Is(err, context.DeadlineExceeded) {
			o = TimedOut
		}
		rec.Outcome, rec.EndedAt = o, now().UTC()
		return rec, err
	}
	screen, err := browser.Do(ctx, Command{Op: "open"})
	if err != nil {
		return stop(BrowserError, err)
	}
	seen := map[string]bool{screen.Path: true}
	var typed []string
	for len(rec.Steps) < p.MaxSteps {
		input, err := userInput(p, screen, rec.Steps)
		if err != nil {
			return stop(ModelError, err)
		}
		res, err := model.Generate(ctx, draft.Request{
			System: prompt, User: input, MaxOutputTokens: maxOutputTokens, PromptVersion: rec.PromptVersion,
		})
		if err != nil {
			return stop(ModelError, err)
		}
		rec.InputTokens += res.InputTokens
		rec.OutputTokens += res.OutputTokens
		rec.ResponseModel = res.ResponseModel
		a, target, err := parseAnswer(res, screen.Elements)
		if err != nil {
			return stop(InvalidAnswer, fmt.Errorf("모델의 답: %w", err))
		}
		if a.Action == "fill" {
			typed = append(typed, a.Text)
		}
		step := Step{
			Step: len(rec.Steps) + 1, At: now().UTC(), Path: screen.Path, Action: a.Action,
			Target: target, Reason: mask(a.Reason, typed), PathAfter: screen.Path,
		}
		if target != nil {
			target.Name = mask(target.Name, typed)
		}
		if a.Action == "click" {
			step.RepeatClick = 1
			if n := len(rec.Steps); n > 0 {
				if last := rec.Steps[n-1]; last.Action == "click" && last.Path == step.Path && *last.Target == *target {
					step.RepeatClick = last.RepeatClick + 1
				}
			}
		}
		if a.Action == "done" || a.Action == "give_up" {
			rec.Steps = append(rec.Steps, step)
			if a.Action == "done" {
				return stop(ClaimedDone, nil)
			}
			return stop(GaveUp, nil)
		}
		c := Command{Op: a.Action, Text: a.Text}
		if a.Target != nil {
			c.Target = *a.Target
		}
		next, err := browser.Do(ctx, c)
		if err != nil {
			rec.Steps = append(rec.Steps, step)
			return stop(BrowserError, err)
		}
		step.PathAfter = next.Path
		step.Returned = next.Path != screen.Path && seen[next.Path]
		seen[next.Path] = true
		rec.Steps = append(rec.Steps, step)
		screen = next
	}
	return stop(StepLimit, nil)
}

// mask는 화면에 쓴 글을 가린다. 모델이 이유에 옮겨 적는 일이 있다.
func mask(s string, typed []string) string {
	for _, t := range typed {
		s = strings.ReplaceAll(s, t, "[가림]")
	}
	return s
}

func userInput(p Persona, s Screen, history []Step) (string, error) {
	type past struct {
		Action    string  `json:"action"`
		Target    *Target `json:"target,omitempty"`
		Reason    string  `json:"reason"`
		PathAfter string  `json:"path_after"`
	}
	in := struct {
		Persona struct {
			Who  string `json:"who"`
			Goal string `json:"goal"`
		} `json:"persona"`
		Screen  Screen `json:"screen"`
		History []past `json:"history"`
	}{Screen: s, History: []past{}}
	in.Persona.Who, in.Persona.Goal = p.Who, p.Goal
	for _, h := range history {
		in.History = append(in.History, past{h.Action, h.Target, h.Reason, h.PathAfter})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(in)
	return buf.String(), err
}

// Span은 r을 고객 데이터 범위의 record.Span으로 만들고 검사한다. 화면의 글과 이유는 넣지 않는다.
// outputRef는 r을 저장한 위치다.
func (r Record) Span(outputRef string) (record.Span, error) {
	status := "failure"
	switch r.Outcome {
	case ClaimedDone, GaveUp, StepLimit:
		status = "success"
	case InvalidAnswer:
		status = "undecidable"
	case TimedOut:
		status = "timeout"
	}
	s := record.Span{
		record.BotID:           "ui-qa",
		record.BotVersion:      r.BotVersion,
		record.Trigger:         "human",
		record.TaskKey:         "ui-qa/virtual-users/" + r.RunID + "/" + r.Persona,
		record.ExecutionStatus: status,
		record.DataScope:       "customer",
		record.InputSource:     "external_text",
		record.PromptVersion:   r.PromptVersion,
		record.ProviderName:    r.Provider,
		record.RequestModel:    r.RequestModel,
		record.InputTokens:     r.InputTokens,
		record.OutputTokens:    r.OutputTokens,
		record.LatencyMs:       r.EndedAt.Sub(r.StartedAt).Milliseconds(),
		record.OutputRef:       outputRef,
		"bot.uiqa.reason":      string(r.Outcome),
	}
	if r.ResponseModel != "" {
		s[record.ResponseModel] = r.ResponseModel
	}
	if err := s.Validate(externalProviders(r.Provider)); err != nil {
		return nil, err
	}
	return s, nil
}
