package main

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/ai-workkit/ui-qa/experiments/parallelism"
)

func passes(int, int) behavior { return behavior{} }

// 조건 10개를 라운드마다 섞어 한 번씩 돌고, 이미지 조건과 동시 실행 수를 지키고, 만든 Job을 모두 지운다.
func TestMeasure(t *testing.T) {
	dir := fakeCommands(t)
	f := startAPI(t, dir, &fakeAPI{behave: passes, pods: map[string]string{"b0-0-1": podJSON("b0-0-1", `{"phase":"Running"}`)}})
	out := filepath.Join(t.TempDir(), "results", "a.jsonl")
	args := []string{"run", "--out", out, "--rounds", "2", "--tests", "2"}
	var stdout bytes.Buffer
	if err := run(t.Context(), args, &stdout); err != nil {
		t.Fatal(err)
	}

	file, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	runs, err := parallelism.ReadRuns(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 20 {
		t.Fatalf("실행 %d개, 기대 20", len(runs))
	}
	type condition struct {
		image       parallelism.Image
		concurrency int
	}
	orders := map[int][]condition{}
	for _, r := range runs {
		c := condition{r.Image, r.Concurrency}
		if slices.Contains(orders[r.Round], c) {
			t.Errorf("라운드 %d에 %v가 두 번 나옴", r.Round, c)
		}
		orders[r.Round] = append(orders[r.Round], c)
		if len(r.Tests) != 2 {
			t.Errorf("%v: 테스트 %d개, 기대 2", c, len(r.Tests))
		}
		for _, x := range r.Tests {
			if x.Outcome != parallelism.Passed {
				t.Errorf("%v: %+v", c, x)
			}
			// 노드 시계의 차이를 빼지 않으면 모든 시간이 기동에 들어가고 준비와 배치가 0이 된다.
			// 컴퓨터가 바빠 왕복이 길면 오차(왕복의 절반)가 가짜 배치의 40ms를 넘어 0이 될 수 있다.
			if r.ClockRTT < 80 && (x.Phases[parallelism.Ready] == 0 || x.Phases[parallelism.Batch] == 0) {
				t.Errorf("%v: 시계 왕복 %dms, %+v", c, r.ClockRTT, x)
			}
		}
	}
	if len(orders[1]) != 10 || len(orders[2]) != 10 || slices.Equal(orders[1], orders[2]) {
		t.Errorf("라운드마다 조건 10개를 새로 섞어야 함: %v", orders)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pods) != 0 || len(f.bad) != 0 {
		t.Errorf("남은 Pod %v, 잘못된 요청 %v", f.pods, f.bad)
	}
	// 실행 이름은 시작한 시각이라 이름순이 실행한 순서다.
	names := slices.Sorted(maps.Keys(f.peak))
	if len(names) != len(runs) {
		t.Fatalf("실행 이름 %d개, 기대 %d", len(names), len(runs))
	}
	for i, r := range runs {
		if want := min(r.Concurrency, 2); f.peak[names[i]] > want {
			t.Errorf("%s 동시 %d: Job이 한꺼번에 %d개", r.Image, r.Concurrency, f.peak[names[i]])
		}
		if want := r.Image == parallelism.Cached; f.hadImage[names[i]] != want {
			t.Errorf("%s 동시 %d: 시작할 때 노드의 이미지 %v", r.Image, r.Concurrency, f.hadImage[names[i]])
		}
	}
	if got := strings.Count(stdout.String(), "실패 0\n"); got != 20 {
		t.Errorf("진행 줄 %d개, 기대 20:\n%s", got, stdout.String())
	}

	var report bytes.Buffer
	if err := run(t.Context(), []string{"report", "--in", out}, &report); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "| cold | 16 | 2 |") {
		t.Errorf("보고에 조건이 없음:\n%s", report.String())
	}
}

// 시계 차이의 오차는 README에 적은 대로 왕복의 절반을 넘지 않는다.
func TestClock(t *testing.T) {
	fakeCommands(t)
	offset, rtt, err := clock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if off := (offset - nodeAhead).Abs(); off > rtt/2+time.Millisecond {
		t.Errorf("차이 %v, 기대 %v, 왕복 %v", offset, nodeAhead, rtt)
	}
}

// 이미 있는 결과 파일에는 쓰지 않는다.
func TestMeasureKeepsExistingFile(t *testing.T) {
	startAPI(t, fakeCommands(t), &fakeAPI{behave: passes})
	out := filepath.Join(t.TempDir(), "a.jsonl")
	if err := os.WriteFile(out, []byte("앞 결과"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"run", "--out", out, "--rounds", "1", "--tests", "1"}, io.Discard); !errors.Is(err, os.ErrExist) {
		t.Errorf("%v", err)
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "앞 결과" {
		t.Errorf("%q %v", data, err)
	}
}

// 지켜보기가 끊긴 실행은 시간 초과로 세지 않고 멈춘다. 기록도 남기지 않는다.
func TestMeasureStopsWhenWatchDrops(t *testing.T) {
	startAPI(t, fakeCommands(t), &fakeAPI{behave: passes, dropping: true})
	out := filepath.Join(t.TempDir(), "a.jsonl")
	err := run(t.Context(), []string{"run", "--out", out, "--rounds", "1", "--tests", "1", "--timeout", "200ms"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "끊김") {
		t.Errorf("%v", err)
	}
	if data, err := os.ReadFile(out); err != nil || len(data) != 0 {
		t.Errorf("%q %v", data, err)
	}
}

// 지우지 못한 이미지로 cold를 재지 않는다.
func TestMeasureStopsWhenImageStays(t *testing.T) {
	dir := fakeCommands(t)
	t.Setenv("FAKE_IMAGE_STAYS", "1")
	if err := os.WriteFile(filepath.Join(dir, "image"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareImage(t.Context(), true); err == nil {
		t.Error("오류가 나야 함")
	}
}

// 멈춘 곳을 읽지 못한 테스트를 기동에서 멈춘 것으로 적으면 어디서 느려졌는지 틀리게 나온다.
func TestStuckTests(t *testing.T) {
	const limit = 300 * time.Millisecond
	for name, c := range map[string]struct {
		behavior behavior
		want     parallelism.Outcome
		stuckIn  parallelism.Phase // 남은 시간이 들어갈 단계
	}{
		"배정되지 않음":    {behavior{stuck: "queue"}, parallelism.TimeoutQueue, parallelism.Queue},
		"컨테이너가 안 뜸":  {behavior{stuck: "startup", logStatus: 400, log: `ContainerCreating`}, parallelism.TimeoutStartup, parallelism.Startup},
		"로그가 비어 있음":  {behavior{stuck: "startup"}, parallelism.TimeoutStartup, parallelism.Startup},
		"배치 도중":      {behavior{stuck: "running", log: "{\"start\":1}\n{\"start\":1,\"ready\":2}\n"}, parallelism.TimeoutRunning, parallelism.Batch},
		"로그 요청이 실패함": {behavior{stuck: "running", logStatus: 500}, parallelism.APIError, parallelism.Other},
		"로그가 아닌 답":   {behavior{stuck: "running", log: "unable to retrieve container logs"}, parallelism.APIError, parallelism.Other},
	} {
		t.Run(name, func(t *testing.T) {
			dir := fakeCommands(t)
			f := startAPI(t, dir, &fakeAPI{behave: func(int, int) behavior { return c.behavior }})
			a, err := connect(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			r := parallelism.Run{Concurrency: 1, Image: parallelism.Cached}
			if err := one(t.Context(), a, plan{tests: 1, timeout: limit}, &r); err != nil {
				t.Fatal(err)
			}
			if len(r.Tests) != 2 || r.Tests[1].Attempt != 2 {
				t.Fatalf("실패한 테스트는 한 번만 다시 돌려야 함: %+v", r.Tests)
			}
			got := r.Tests[0]
			if got.Outcome != c.want {
				t.Errorf("결과 %s, 기대 %s", got.Outcome, c.want)
			}
			path := parallelism.LongestPath(parallelism.Run{Tests: r.Tests[:1]})
			for phase, ms := range path.Phases {
				if phase != c.stuckIn && ms > path.Phases[c.stuckIn] {
					t.Errorf("%s가 가장 길어야 함: %v", c.stuckIn, path.Phases)
				}
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.pods) != 0 {
				t.Errorf("Job을 지우지 않음: %v", f.pods)
			}
		})
	}
}

// 노드가 배치에 내줄 자원은 도커의 크기와 상관없이 CPU 4개, 6GiB다.
func TestUpReservesTheRest(t *testing.T) {
	dir := fakeCommands(t)
	t.Setenv("FAKE_DOCKER_INFO", "8 8589934592")
	if err := run(t.Context(), []string{"up"}, io.Discard); err == nil {
		t.Fatal("가짜 kind가 낸 오류가 나와야 함")
	}
	data, err := os.ReadFile(filepath.Join(dir, "kind.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Nodes []struct {
			Patches []string `yaml:"kubeadmConfigPatches"`
		}
	}
	if err := yaml.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	var kubelet struct {
		Reserved map[string]string `yaml:"systemReserved"`
	}
	if err := yaml.Unmarshal([]byte(config.Nodes[0].Patches[0]), &kubelet); err != nil {
		t.Fatal(err)
	}
	if kubelet.Reserved["cpu"] != "4" || kubelet.Reserved["memory"] != "2048Mi" {
		t.Errorf("예약 %v, 기대 CPU 4와 2048Mi", kubelet.Reserved)
	}
	// 사용자의 kubeconfig를 바꾸지 않는다.
	if got := calls(t, dir); len(got) != 2 || !strings.Contains(got[1], " --kubeconfig ") {
		t.Errorf("%q", got)
	}
}

func TestUpRefusesSmallDocker(t *testing.T) {
	for _, info := range []string{"4 8589934592", "8 6442450944", "없음"} {
		dir := fakeCommands(t)
		t.Setenv("FAKE_DOCKER_INFO", info)
		if err := run(t.Context(), []string{"up"}, io.Discard); err == nil {
			t.Errorf("%s: 오류가 나야 함", info)
		}
		if got := calls(t, dir); len(got) != 1 {
			t.Errorf("%s: 아무것도 만들지 않아야 함: %q", info, got)
		}
	}
}

// up이 만든 세 가지만 이름으로 지우고, 하나가 실패해도 나머지를 지운다.
func TestDown(t *testing.T) {
	for _, fails := range []string{"", "1"} {
		dir := fakeCommands(t)
		t.Setenv("FAKE_DOWN_FAILS", fails)
		if err := run(t.Context(), []string{"down"}, io.Discard); (err != nil) != (fails != "") {
			t.Errorf("실패 %q: %v", fails, err)
		}
		want := []string{
			"kind delete cluster --name uiqa-parallelism --kubeconfig ",
			"docker rm -f -v uiqa-parallelism-registry",
			"docker image rm -f 127.0.0.1:20939/batch:1",
		}
		if got := calls(t, dir); !slices.EqualFunc(got, want, strings.HasPrefix) {
			t.Errorf("%q", got)
		}
	}
}
