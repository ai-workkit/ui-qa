package virtualusers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ai-workkit/ui-qa/demo"
	"github.com/ai-workkit/ui-qa/serverlog"
)

// 헤맨 자리의 종류다.
const (
	RepeatClick = "반복 클릭"
	Exit        = "이탈"
)

// rageClicks는 헤맨 것으로 보지 않는 가장 많은 클릭 수다. 이보다 많이 누르면 반복 클릭이다.
const (
	rageClicks = 3
	rageWindow = time.Second // 정확히 1초도 포함한다
)

// Place는 고객이 헤맨 자리다. 반복 클릭은 요소, 이탈은 화면까지 구분한다.
type Place struct {
	Kind, Path string
	Target     Target
}

// Signals는 세션 여럿의 헤맨 자리와 깔때기다. 가상과 실제를 같은 형식으로 센다.
type Signals struct {
	Sessions int
	Places   map[Place]int // 그 자리에서 헤맨 세션 수
	Reached  []int         // Stages마다 이른 세션 수
}

// Stages는 깔때기 단계다. 가상과 실제 모두 서버 로그의 이벤트로 센다.
var Stages = []struct{ Name, Event, Path string }{
	{"상품 담기", "cart.item_added", "/api/cart"},
	{"장바구니 화면", "page.viewed", "/cart"},
	{"주문 화면", "page.viewed", "/checkout"},
	{"주문 완료", "order.submitted", "/api/orders"},
}

// ReadEvents는 데모가 쓴 클릭 기록을 읽는다. 한 줄이라도 형식에 맞지 않으면 오류다.
func ReadEvents(path string) ([]demo.Event, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var events []demo.Event
	n := 0
	for line := range bytes.Lines(data) {
		n++
		var e demo.Event
		if err := decodeStrict(line, &e); err != nil {
			return nil, fmt.Errorf("%s %d번 줄: %w", path, n, err)
		}
		if !bytes.HasSuffix(line, []byte("\n")) || e.At.IsZero() || e.Session == "" || e.Path == "" ||
			e.Type != demo.EventView && e.Type != demo.EventClick || (e.Type == demo.EventClick) != (e.Target != nil) {
			return nil, fmt.Errorf("%s %d번 줄: 형식이 다름", path, n)
		}
		events = append(events, e)
	}
	return events, nil
}

// ReadRecords는 vu run이 dir에 남긴 runID의 기록을 모두 읽는다.
func ReadRecords(dir, runID string) ([]Record, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%s: 가상 고객의 기록이 없음", dir)
	}
	var recs []Record
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var r Record
		if err := decodeStrict(data, &r); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if r.Version != 1 || r.RunID != runID || r.TestID != TestID(runID, r.Persona) || r.Finished() && len(r.Steps) == 0 {
			return nil, fmt.Errorf("%s: 실행 %s의 기록이 아니거나 형식이 다름", path, runID)
		}
		recs = append(recs, r)
	}
	return recs, nil
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSON 뒤에 다른 글이 있음")
	}
	return nil
}

// Finished는 가상 고객이 스스로 끝냈거나 단계를 다 쓴 실행이다.
func (r Record) Finished() bool {
	return r.Outcome == ClaimedDone || r.Outcome == GaveUp || r.Outcome == StepLimit
}

// ActualSignals는 클릭 기록과 그때의 서버 로그로 세션의 신호를 센다.
// 두 파일의 세션이 다르면 빠진 신호가 있으므로 오류다.
func ActualSignals(events []demo.Event, log []serverlog.Record) (Signals, error) {
	personas, err := Personas()
	if err != nil {
		return Signals{}, err
	}
	sessions := map[string][]demo.Event{}
	for _, e := range events {
		if slices.ContainsFunc(personas, func(p Persona) bool { return strings.HasSuffix(e.Session, TestID("", p.ID)) }) {
			return Signals{}, fmt.Errorf("세션 %s: 가상 고객의 실행이 실제 신호에 섞임", e.Session)
		}
		sessions[e.Session] = append(sessions[e.Session], e)
	}
	if len(sessions) == 0 {
		return Signals{}, errors.New("클릭 기록에 세션이 없음")
	}
	logs := bySession(log)
	for id, entries := range logs {
		if len(sessions[id]) == 0 && slices.ContainsFunc(entries, func(e serverlog.Record) bool { return e.Event == "page.viewed" }) {
			return Signals{}, fmt.Errorf("세션 %s: 서버 로그에는 있는데 클릭 기록이 없음", id)
		}
	}
	s := newSignals()
	for id, events := range sessions {
		if len(logs[id]) == 0 {
			return Signals{}, fmt.Errorf("세션 %s: 클릭 기록에는 있는데 서버 로그에 없음", id)
		}
		// 요청이 뒤바뀌어 도착할 수 있다.
		slices.SortStableFunc(events, func(a, b demo.Event) int { return a.At.Compare(b.At) })
		clicks := map[Place][]time.Time{}
		for _, e := range events {
			if e.Type == demo.EventClick {
				p := Place{RepeatClick, e.Path, Target(*e.Target)}
				clicks[p] = append(clicks[p], e.At)
			}
		}
		var places []Place
		for p, times := range clicks {
			if rage(times) {
				places = append(places, p)
			}
		}
		s.add(logs[id], places, events[len(events)-1].Path)
	}
	return s, nil
}

// rage는 시각 순서로 놓인 클릭에서 1초 안에 3번 넘게 누른 때가 있는지 본다.
func rage(times []time.Time) bool {
	for i := rageClicks; i < len(times); i++ {
		if times[i].Sub(times[i-rageClicks]) <= rageWindow {
			return true
		}
	}
	return false
}

// VirtualSignals는 가상 고객의 기록과 그때의 서버 로그로 신호를 센다. 중간에 멈춘 실행은 뺀다.
// 단계 사이에 모델의 응답 시간이 있어 1초는 보지 않고 잇달아 누른 횟수만 본다.
func VirtualSignals(recs []Record, log []serverlog.Record) (Signals, error) {
	logs := bySession(log)
	s := newSignals()
	for _, r := range recs {
		if !r.Finished() {
			continue
		}
		if len(logs[r.TestID]) == 0 {
			return Signals{}, fmt.Errorf("%s: 서버 로그에 없음", r.TestID)
		}
		var places []Place
		for _, step := range r.Steps {
			if step.RepeatClick == rageClicks+1 && step.Target != nil {
				places = append(places, Place{RepeatClick, step.Path, *step.Target})
			}
		}
		s.add(logs[r.TestID], places, r.Steps[len(r.Steps)-1].PathAfter)
	}
	return s, nil
}

func newSignals() Signals { return Signals{Places: map[Place]int{}, Reached: make([]int, len(Stages))} }

// add는 세션 하나를 더한다. repeated는 반복 클릭한 자리, last는 마지막 화면이다.
func (s *Signals) add(log []serverlog.Record, repeated []Place, last string) {
	s.Sessions++
	ordered := false
	for i, stage := range Stages {
		if slices.ContainsFunc(log, func(e serverlog.Record) bool { return e.Event == stage.Event && e.Path == stage.Path }) {
			s.Reached[i]++
			ordered = i == len(Stages)-1
		}
	}
	places := map[Place]bool{}
	for _, p := range repeated {
		places[p] = true
	}
	if !ordered {
		places[Place{Kind: Exit, Path: last}] = true
	}
	for p := range places {
		s.Places[p]++
	}
}

func bySession(log []serverlog.Record) map[string][]serverlog.Record {
	out := map[string][]serverlog.Record{}
	for _, e := range log {
		if e.TestID != "" {
			out[e.TestID] = append(out[e.TestID], e)
		}
	}
	return out
}
