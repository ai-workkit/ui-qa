package main

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/ui-qa/experiments/parallelism"
)

func TestPhases(t *testing.T) {
	begin := time.Unix(1000, 0)
	at := func(ms int) time.Time { return begin.Add(time.Duration(ms) * time.Millisecond) }
	const offset = 3 * time.Second // 노드 시계가 앞섬
	node := func(ms int) int64 { return at(ms).Add(offset).UnixNano() }

	for name, c := range map[string]struct {
		scheduled time.Time
		stamps    stamps
		want      map[parallelism.Phase]int64
	}{
		"끝까지 감": {at(100), stamps{node(300), node(800), node(2800)}, map[parallelism.Phase]int64{
			parallelism.Queue: 100, parallelism.Startup: 200, parallelism.Ready: 500, parallelism.Batch: 2000, parallelism.Result: 200}},
		"배정되지 않음": {time.Time{}, stamps{}, map[parallelism.Phase]int64{parallelism.Queue: 3000}},
		"시작하지 못함": {at(100), stamps{}, map[parallelism.Phase]int64{parallelism.Queue: 100, parallelism.Startup: 2900}},
		"배치 도중 멈춤": {at(100), stamps{node(300), node(800), 0}, map[parallelism.Phase]int64{
			parallelism.Queue: 100, parallelism.Startup: 200, parallelism.Ready: 500, parallelism.Batch: 2200}},
		"시계 오차로 뒤집힘": {at(100), stamps{node(90), node(800), node(3010)}, map[parallelism.Phase]int64{
			parallelism.Queue: 100, parallelism.Startup: 0, parallelism.Ready: 700, parallelism.Batch: 2200, parallelism.Result: 0}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := phases(begin, c.scheduled, at(3000), c.stamps, offset); !maps.Equal(got, c.want) {
				t.Errorf("%v, 기대 %v", got, c.want)
			}
		})
	}
}

func TestTimeoutAt(t *testing.T) {
	for _, c := range []struct {
		stamps stamps
		want   parallelism.Outcome
	}{
		{stamps{}, parallelism.TimeoutStartup}, {stamps{Start: 11}, parallelism.TimeoutStartup},
		{stamps{Start: 5}, parallelism.TimeoutRunning}, {stamps{5, 6, 11}, parallelism.TimeoutRunning},
		{stamps{5, 6, 9}, parallelism.TimeoutResult},
	} {
		if got := timeoutAt(c.stamps, 10); got != c.want {
			t.Errorf("%+v: %s, 기대 %s", c.stamps, got, c.want)
		}
	}
}

func TestFinished(t *testing.T) {
	for status, want := range map[string]parallelism.Outcome{
		`{"phase":"Pending"}`:   "",
		`{"phase":"Succeeded"}`: parallelism.Passed,
		`{"phase":"Failed"}`:    parallelism.BatchFailed,
		`{"phase":"Failed","containerStatuses":[{"state":{"terminated":{"reason":"OOMKilled"}}}]}`:       parallelism.OOMKilled,
		`{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"ImagePullBackOff"}}}]}`:  parallelism.ImagePull,
		`{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"ContainerCreating"}}}]}`: "",
	} {
		var p pod
		if err := json.Unmarshal([]byte(`{"status":`+status+`}`), &p); err != nil {
			t.Fatal(err)
		}
		if got, done := finished(p); got != want || done != (want != "") {
			t.Errorf("%s: %q %v, 기대 %q", status, got, done, want)
		}
	}
}

// 배정 시각은 처음 본 때로 남고, 지운 Pod의 이벤트는 마지막 상태를 바꾸지 않는다.
func TestWatcher(t *testing.T) {
	event := func(kind, phase string) string {
		return `{"type":"` + kind + `","object":{"metadata":{"labels":{"batch.kubernetes.io/job-name":"b1"}},` +
			`"status":{"phase":"` + phase + `","conditions":[{"type":"PodScheduled","status":"True"}]}}}`
	}
	w := &watcher{pods: map[string]*observed{}, changed: make(chan struct{})}
	_, changed := w.get("b1")
	stream := event("ADDED", "Pending") + event("MODIFIED", "Succeeded") + event("DELETED", "Running")
	if err := w.follow(io.NopCloser(strings.NewReader(stream))); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	select {
	case <-changed:
	default:
		t.Error("바뀐 것을 알리지 않음")
	}
	o, _ := w.get("b1")
	if o.scheduled.IsZero() || o.last.Status.Phase != "Succeeded" {
		t.Errorf("%+v", o)
	}
	if other, _ := w.get("b2"); !other.scheduled.IsZero() {
		t.Error("다른 Job에 섞임")
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"x"}, {"up", "1"}, {"down", "1"}, {"run"}, {"run", "--out", "a", "--rounds", "0"}, {"report"}} {
		if err := run(t.Context(), args, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}
