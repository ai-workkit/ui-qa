package parallelism

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// Phase는 테스트 하나의 시간을 나눈 단계다.
type Phase string

// 단계는 이 순서로 이어진다. Other는 어느 단계로도 설명하지 못한 시간이다.
const (
	Queue   Phase = "queue"   // Job 생성 요청 → 노드 배정
	Startup Phase = "startup" // 노드 배정 → 컨테이너 프로세스 시작
	Ready   Phase = "ready"   // 프로세스 시작 → 준비 끝
	Batch   Phase = "batch"   // 배치 시작 → 종료
	Result  Phase = "result"  // 배치 종료 → 테스트가 결과를 확인
	Other   Phase = "other"
)

// Phases는 보고에 쓰는 순서의 단계다.
var Phases = []Phase{Queue, Startup, Ready, Batch, Result, Other}

// Outcome은 테스트 하나의 끝이다.
type Outcome string

// Passed가 아닌 값은 모두 실패다. 시간 초과는 어느 단계에서 멈췄는지로 나눈다.
const (
	Passed         Outcome = "passed"
	TimeoutQueue   Outcome = "timeout_queue"
	TimeoutStartup Outcome = "timeout_startup"
	TimeoutRunning Outcome = "timeout_running"
	TimeoutResult  Outcome = "timeout_result" // 배치는 끝났지만 테스트가 끝난 것을 보지 못함
	ImagePull      Outcome = "image_pull"
	OOMKilled      Outcome = "oom_killed"
	BatchFailed    Outcome = "batch_failed"
	APIError       Outcome = "api_error"
)

var outcomes = []Outcome{
	Passed, TimeoutQueue, TimeoutStartup, TimeoutRunning, TimeoutResult, ImagePull, OOMKilled, BatchFailed, APIError,
}

// Image는 실행을 시작할 때 노드에 이미지가 있는지다.
type Image string

const (
	Cached Image = "cached" // 노드에 미리 받아 둠
	Cold   Image = "cold"   // 실행마다 노드에서 지우고 시작
)

// Test는 테스트 한 번의 기록이다. 시각은 실행 시작부터의 밀리초다.
type Test struct {
	Index   int             `json:"index"`
	Worker  int             `json:"worker"`
	Attempt int             `json:"attempt"` // 1, 실패해 다시 돌린 것은 2
	Start   int64           `json:"start_ms"`
	End     int64           `json:"end_ms"`
	Phases  map[Phase]int64 `json:"phases_ms"` // Other는 넣지 않고 계산한다
	Outcome Outcome         `json:"outcome"`
}

// Run은 조건 하나의 실행 한 번이다.
type Run struct {
	Round       int   `json:"round"`
	Concurrency int   `json:"concurrency"`
	Image       Image `json:"image"`
	// ClockRTT는 노드 시계와의 차이를 잰 왕복 시간이다. 단계 경계의 오차는 이 값의 절반까지다.
	ClockRTT int64  `json:"clock_rtt_ms"`
	Tests    []Test `json:"tests"`
}

// check는 계산에 쓸 수 없는 기록을 거부한다.
func (r Run) check() error {
	if r.Concurrency < 1 || r.Image != Cached && r.Image != Cold {
		return errors.New("조건을 읽지 못함")
	}
	if !slices.ContainsFunc(r.Tests, func(t Test) bool { return t.Attempt == 1 }) {
		return errors.New("첫 시도가 없음")
	}
	for _, t := range r.Tests {
		var sum int64
		for p, ms := range t.Phases {
			if !slices.Contains(Phases, p) || p == Other || ms < 0 {
				return fmt.Errorf("테스트 %d: 단계 %q의 값이 잘못됨", t.Index, p)
			}
			sum += ms
		}
		switch {
		case t.Start < 0 || t.End < t.Start || sum > t.End-t.Start:
			return fmt.Errorf("테스트 %d: 단계의 합이 전체 시간보다 김", t.Index)
		case !slices.Contains(outcomes, t.Outcome):
			return fmt.Errorf("테스트 %d: 모르는 결과 %q", t.Index, t.Outcome)
		case t.Attempt != 1 && t.Attempt != 2:
			return fmt.Errorf("테스트 %d: attempt는 1이나 2", t.Index)
		}
	}
	return nil
}

// ReadRuns는 한 줄에 실행 하나인 JSONL을 읽는다.
func ReadRuns(r io.Reader) ([]Run, error) {
	var out []Run
	s := bufio.NewScanner(r)
	s.Buffer(nil, 4<<20)
	for n := 1; s.Scan(); n++ {
		var run Run
		if err := json.Unmarshal(s.Bytes(), &run); err != nil {
			return nil, fmt.Errorf("%d번째 줄: %w", n, err)
		}
		if err := run.check(); err != nil {
			return nil, fmt.Errorf("%d번째 줄: %w", n, err)
		}
		out = append(out, run)
	}
	return out, s.Err()
}
