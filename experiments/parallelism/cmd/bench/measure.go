package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ai-workkit/ui-qa/experiments/parallelism"
)

const (
	jobsPath = "/apis/batch/v1/namespaces/default/jobs"
	podsPath = "/api/v1/namespaces/default/pods"
	jobLabel = "batch.kubernetes.io/job-name"
	// 한 번 요청이 이보다 오래 걸리면 API 서버의 문제로 본다.
	requestTimeout = 10 * time.Second
)

var concurrencies = []int{1, 2, 4, 8, 16}

type plan struct {
	rounds, tests int
	timeout       time.Duration
	seed          uint64
}

// measure는 라운드마다 모든 조건을 새로 섞어 한 번씩 실행한다. 컴퓨터 상태가 바뀌어도 한 조건에만 몰리지 않는다.
func measure(ctx context.Context, p plan, out string, stdout io.Writer) (err error) {
	a, err := connect(ctx)
	if err != nil {
		return err
	}
	// 도중에 멈춘 앞 실행의 Job이 남아 있을 수 있다. 이 클러스터에는 실험의 Job만 있다.
	body, err := a.call(ctx, "DELETE", jobsPath+"?propagationPolicy=Background", nil)
	if err != nil {
		return err
	}
	if err := errors.Join(body.Close(), waitEmpty(ctx, a)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	var conditions []parallelism.Run
	for _, image := range []parallelism.Image{parallelism.Cached, parallelism.Cold} {
		for _, c := range concurrencies {
			conditions = append(conditions, parallelism.Run{Concurrency: c, Image: image})
		}
	}
	random := rand.New(rand.NewPCG(p.seed, 0))
	for round := 1; round <= p.rounds; round++ {
		random.Shuffle(len(conditions), func(i, j int) { conditions[i], conditions[j] = conditions[j], conditions[i] })
		for _, r := range conditions {
			r.Round = round
			if err := one(ctx, a, p, &r); err != nil {
				return fmt.Errorf("라운드 %d, %s, 동시 %d: %w", round, r.Image, r.Concurrency, err)
			}
			line, err := json.Marshal(r)
			if err != nil {
				return err
			}
			if _, err := f.Write(append(line, '\n')); err != nil {
				return err
			}
			path := parallelism.LongestPath(r)
			failed := slices.DeleteFunc(slices.Clone(r.Tests), func(t parallelism.Test) bool {
				return t.Attempt == 2 || t.Outcome == parallelism.Passed
			})
			if _, err := fmt.Fprintf(stdout, "라운드 %d %s 동시 %d: %.1f초, 실패 %d\n",
				round, r.Image, r.Concurrency, float64(path.Total)/1000, len(failed)); err != nil {
				return err
			}
		}
	}
	return nil
}

// one은 조건 하나를 한 번 실행하고 r에 기록을 채운다.
func one(ctx context.Context, a api, p plan, r *parallelism.Run) error {
	if err := waitEmpty(ctx, a); err != nil {
		return err
	}
	if err := prepareImage(ctx, r.Image == parallelism.Cold); err != nil {
		return err
	}
	offset, rtt, err := clock(ctx)
	if err != nil {
		return err
	}
	r.ClockRTT = rtt.Milliseconds()

	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	w := &watcher{pods: map[string]*observed{}, changed: make(chan struct{})}
	stream, err := a.call(watchCtx, "GET", podsPath+"?watch=1", nil)
	if err != nil {
		return err
	}
	watched := make(chan error, 1)
	go func() { watched <- w.follow(stream) }()

	started := time.Now()
	b := bench{api: a, watcher: w, started: started, offset: offset, timeout: p.timeout,
		prefix: fmt.Sprintf("b%d", started.UnixMilli())}
	indexes := make([]int, p.tests)
	for i := range indexes {
		indexes[i] = i
	}
	r.Tests = b.all(ctx, r.Concurrency, 1, indexes)
	var again []int
	for _, t := range r.Tests {
		if t.Outcome != parallelism.Passed {
			again = append(again, t.Index)
		}
	}
	r.Tests = append(r.Tests, b.all(ctx, r.Concurrency, 2, again)...)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// 지켜보기가 먼저 끊긴 실행은 시간 초과와 구분할 수 없어 버린다.
	select {
	case err := <-watched:
		return fmt.Errorf("지켜보던 Pod 목록이 끊김: %w", err)
	default:
		return nil
	}
}

func waitEmpty(ctx context.Context, a api) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		body, err := a.call(ctx, "GET", podsPath, nil)
		if err != nil {
			return err
		}
		var list struct{ Items []json.RawMessage }
		err = json.NewDecoder(body).Decode(&list)
		if err := errors.Join(err, body.Close()); err != nil {
			return err
		}
		if len(list.Items) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("앞 실행의 Pod이 남음: %w", ctx.Err())
		case <-time.After(300 * time.Millisecond):
		}
	}
}

type pod struct {
	Metadata struct {
		Name   string
		Labels map[string]string
	}
	Status struct {
		Phase      string
		Conditions []struct{ Type, Status string }

		ContainerStatuses []struct {
			State struct {
				Waiting    *struct{ Reason string }
				Terminated *struct{ Reason, Message string }
			}
		}
	}
}

func (p pod) scheduled() bool {
	for _, c := range p.Status.Conditions {
		if c.Type == "PodScheduled" && c.Status == "True" {
			return true
		}
	}
	return false
}

// observed는 Pod의 마지막 상태와, 노드에 배정된 것을 처음 본 시각이다.
type observed struct {
	last      pod
	scheduled time.Time
}

// watcher는 Job 이름별로 Pod을 지켜본다. 쿠버네티스가 남기는 시각은 1초 단위라 도착한 시각을 쓴다.
type watcher struct {
	mu      sync.Mutex
	pods    map[string]*observed
	changed chan struct{} // 바뀔 때마다 닫고 새로 만든다
}

func (w *watcher) follow(stream io.ReadCloser) error {
	defer func() { _ = stream.Close() }()
	d := json.NewDecoder(stream)
	for {
		var event struct {
			Type   string
			Object pod
		}
		if err := d.Decode(&event); err != nil {
			return err
		}
		now := time.Now()
		if event.Type != "ADDED" && event.Type != "MODIFIED" {
			continue
		}
		w.mu.Lock()
		job := event.Object.Metadata.Labels[jobLabel]
		o := w.pods[job]
		if o == nil {
			o = &observed{}
			w.pods[job] = o
		}
		o.last = event.Object
		if o.scheduled.IsZero() && event.Object.scheduled() {
			o.scheduled = now
		}
		close(w.changed)
		w.changed = make(chan struct{})
		w.mu.Unlock()
	}
}

func (w *watcher) get(job string) (observed, <-chan struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if o := w.pods[job]; o != nil {
		return *o, w.changed
	}
	return observed{}, w.changed
}

type bench struct {
	api     api
	watcher *watcher
	started time.Time
	offset  time.Duration // 노드 시계 - 이 컴퓨터 시계
	timeout time.Duration
	prefix  string
}

// all은 indexes를 작업자 수만큼 나눠 돌린다. 작업자는 앞 테스트를 끝내야 다음 것을 가져간다.
func (b bench) all(ctx context.Context, workers, attempt int, indexes []int) []parallelism.Test {
	next := make(chan int, len(indexes))
	for _, i := range indexes {
		next <- i
	}
	close(next)
	var mu sync.Mutex
	var tests []parallelism.Test
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := range next {
				t := b.test(ctx, i, attempt)
				t.Worker = worker
				mu.Lock()
				tests = append(tests, t)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(tests, func(x, y parallelism.Test) int { return x.Index - y.Index })
	return tests
}

func manifest(name string) []byte {
	resources := map[string]any{
		"requests": map[string]string{"cpu": "500m", "memory": "128Mi"},
		"limits":   map[string]string{"cpu": "1", "memory": "128Mi"},
	}
	data, err := json.Marshal(map[string]any{
		"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": name},
		"spec": map[string]any{"backoffLimit": 0, "template": map[string]any{"spec": map[string]any{
			"restartPolicy": "Never", "automountServiceAccountToken": false, "terminationGracePeriodSeconds": 0,
			"containers": []any{map[string]any{
				"name": "batch", "image": image, "imagePullPolicy": "IfNotPresent", "resources": resources,
			}},
		}}},
	})
	if err != nil {
		panic(err) // 문자열과 정수만 담음
	}
	return data
}

// test는 배치 Job 하나를 만들고 끝나기를 기다린다. 제한 시간은 생성 요청부터 센다.
func (b bench) test(ctx context.Context, index, attempt int) parallelism.Test {
	name := fmt.Sprintf("%s-%d-%d", b.prefix, index, attempt)
	begin := time.Now()
	t := parallelism.Test{Index: index, Attempt: attempt, Start: begin.Sub(b.started).Milliseconds()}
	var seen observed
	seen, t.Outcome = b.wait(ctx, name, begin)
	confirmed := time.Now()

	var s stamps
	var logErr error
	if message, ok := terminated(seen.last); ok && t.Outcome == parallelism.Passed {
		if json.Unmarshal([]byte(message), &s) != nil || s.End == 0 {
			t.Outcome = parallelism.BatchFailed
		}
	} else if !seen.scheduled.IsZero() {
		s, logErr = b.logged(ctx, seen.last.Metadata.Name)
		switch {
		case t.Outcome != parallelism.TimeoutStartup:
		case logErr != nil:
			t.Outcome = parallelism.APIError
		default:
			t.Outcome = timeoutAt(s, confirmed.Add(b.offset).UnixNano())
		}
	}
	t.Phases = phases(begin, seen.scheduled, confirmed, s, b.offset)
	if logErr != nil {
		// 어디까지 갔는지 모르는 시간을 기동으로 적지 않는다. 빼 두면 Other로 나온다.
		delete(t.Phases, parallelism.Startup)
	}
	b.remove(ctx, name)
	t.End = time.Since(b.started).Milliseconds()
	return t
}

// wait는 Job을 만들고 끝, 시간 초과, 시작할 수 없는 상태 가운데 먼저 온 것을 돌려준다.
func (b bench) wait(ctx context.Context, name string, begin time.Time) (observed, parallelism.Outcome) {
	ctx, cancel := context.WithDeadline(ctx, begin.Add(b.timeout))
	defer cancel()
	createCtx, cancelCreate := context.WithTimeout(ctx, requestTimeout)
	defer cancelCreate()
	body, err := b.api.call(createCtx, "POST", jobsPath, manifest(name))
	if err != nil {
		return observed{}, parallelism.APIError
	}
	_ = body.Close()
	for {
		o, changed := b.watcher.get(name)
		if outcome, done := finished(o.last); done {
			return o, outcome
		}
		select {
		case <-changed:
		case <-ctx.Done():
			if o.scheduled.IsZero() {
				return o, parallelism.TimeoutQueue
			}
			return o, parallelism.TimeoutStartup
		}
	}
}

// timeoutAt은 제한 시간이 다 됐을 때 배치가 어디에 있었는지다. 로그를 읽는 동안 지나간 시각은 세지 않는다.
func timeoutAt(s stamps, limit int64) parallelism.Outcome {
	switch {
	case s.Start == 0 || s.Start > limit:
		return parallelism.TimeoutStartup
	case s.End == 0 || s.End > limit:
		return parallelism.TimeoutRunning
	}
	return parallelism.TimeoutResult
}

func terminated(p pod) (message string, ok bool) {
	for _, c := range p.Status.ContainerStatuses {
		if c.State.Terminated != nil {
			return c.State.Terminated.Message, true
		}
	}
	return "", false
}

// finished는 더 기다릴 필요가 없는 Pod인지 본다.
func finished(p pod) (parallelism.Outcome, bool) {
	for _, c := range p.Status.ContainerStatuses {
		switch {
		case c.State.Terminated != nil && c.State.Terminated.Reason == "OOMKilled":
			return parallelism.OOMKilled, true
		case c.State.Waiting != nil && slices.Contains([]string{"ImagePullBackOff", "ErrImagePull"}, c.State.Waiting.Reason):
			return parallelism.ImagePull, true
		}
	}
	switch p.Status.Phase {
	case "Succeeded":
		return parallelism.Passed, true
	case "Failed":
		return parallelism.BatchFailed, true
	}
	return "", false
}

// stamps는 배치가 노드 시계로 남긴 시각이다. 0은 거기까지 가지 못한 것이다.
type stamps struct{ Start, Ready, End int64 }

// logged는 끝까지 가지 못한 배치의 마지막 로그 줄이다. 아직 시작하지 않았으면 0이다.
func (b bench) logged(ctx context.Context, pod string) (stamps, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	body, err := b.api.call(ctx, "GET", podsPath+"/"+pod+"/log", nil)
	// 컨테이너가 뜨기 전에 로그를 읽으면 API가 400으로 답한다.
	if status, ok := errors.AsType[statusError](err); ok && status.code == http.StatusBadRequest {
		return stamps{}, nil
	}
	if err != nil {
		return stamps{}, err
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, 1<<16))
	if err != nil {
		return stamps{}, err
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return stamps{}, nil
	}
	var s stamps
	err = json.Unmarshal([]byte(text[strings.LastIndex(text, "\n")+1:]), &s)
	return s, err
}

func (b bench) remove(ctx context.Context, name string) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	// 지우지 못한 Job은 다음 실행 전의 waitEmpty에서 드러난다.
	if body, err := b.api.call(ctx, "DELETE", jobsPath+"/"+name+"?propagationPolicy=Background", nil); err == nil {
		_ = body.Close()
	}
}

// phases는 이어진 경계로 시간을 나눈다. 지나지 못한 경계에서 멈추고 남은 시간을 그 단계에 넣는다.
// 시계 오차로 경계가 뒤집히면 앞 경계에 맞춘다.
func phases(begin, scheduled, confirmed time.Time, s stamps, offset time.Duration) map[parallelism.Phase]int64 {
	inside := func(ns int64) time.Time {
		if ns == 0 {
			return time.Time{}
		}
		return time.Unix(0, ns).Add(-offset)
	}
	// Round(0)은 단조 시계를 떼어 벽시계끼리 비교하게 한다.
	at, last := begin.Round(0), confirmed.Round(0)
	out := map[parallelism.Phase]int64{}
	for _, step := range []struct {
		phase parallelism.Phase
		end   time.Time
	}{
		{parallelism.Queue, scheduled.Round(0)}, {parallelism.Startup, inside(s.Start)},
		{parallelism.Ready, inside(s.Ready)}, {parallelism.Batch, inside(s.End)}, {parallelism.Result, last},
	} {
		end := step.end
		if end.IsZero() || end.After(last) {
			end = last
		}
		if end.Before(at) {
			end = at
		}
		out[step.phase] = end.Sub(at).Milliseconds()
		at = end
		if step.end.IsZero() {
			break
		}
	}
	return out
}
