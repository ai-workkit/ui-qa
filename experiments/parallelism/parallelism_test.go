package parallelism

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

func test(index, worker int, start, end int64, o Outcome, phases map[Phase]int64) Test {
	return Test{Index: index, Worker: worker, Attempt: 1, Start: start, End: end, Phases: phases, Outcome: o}
}

func TestLongestPath(t *testing.T) {
	r := Run{Tests: []Test{
		test(0, 0, 0, 100, Passed, map[Phase]int64{Queue: 10, Batch: 80}),
		test(1, 1, 0, 300, Passed, map[Phase]int64{Queue: 200, Batch: 100}),
		test(2, 0, 110, 400, Passed, map[Phase]int64{Startup: 50, Batch: 200}),
		// 다시 실행은 첫 시도의 경로에 들어가지 않는다.
		{Index: 2, Worker: 1, Attempt: 2, Start: 400, End: 900, Outcome: Passed},
	}}
	got := LongestPath(r)
	if got.Total != 400 || !slices.Equal(got.Tests, []int{0, 2}) {
		t.Errorf("전체 %d, 테스트 %v", got.Total, got.Tests)
	}
	// 100-90 + 110-100 + 290-250 = 60
	want := map[Phase]int64{Queue: 10, Startup: 50, Batch: 280, Other: 60}
	if !maps.Equal(got.Phases, want) {
		t.Errorf("단계 %v, 기대 %v", got.Phases, want)
	}
	var sum int64
	for _, ms := range got.Phases {
		sum += ms
	}
	if sum != got.Total {
		t.Errorf("단계의 합 %d가 전체 %d와 다름", sum, got.Total)
	}
}

func TestMedian(t *testing.T) {
	for _, c := range []struct {
		in   []int64
		want int64
	}{{nil, 0}, {[]int64{3}, 3}, {[]int64{9, 1, 5}, 5}, {[]int64{8, 2, 4, 6}, 5}} {
		if got := median(c.in); got != c.want {
			t.Errorf("%v: %d, 기대 %d", c.in, got, c.want)
		}
	}
}

const good = `{"round":1,"concurrency":2,"image":"cached","clock_rtt_ms":40,"tests":[` +
	`{"index":0,"worker":0,"attempt":1,"start_ms":0,"end_ms":5000,"phases_ms":{"queue":100,"batch":4000},"outcome":"passed"},` +
	`{"index":1,"worker":1,"attempt":1,"start_ms":0,"end_ms":15000,"phases_ms":{"queue":15000},"outcome":"timeout_queue"},` +
	`{"index":1,"worker":0,"attempt":2,"start_ms":15000,"end_ms":20000,"phases_ms":{"batch":4000},"outcome":"passed"}]}`

func TestMarkdown(t *testing.T) {
	runs, err := ReadRuns(strings.NewReader(good + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := Markdown(runs)
	for _, want := range []string{
		"| cached | 2 | 1 | 15.0 | 15.0 | 20.0 | 50.0% (1/2) | 1 | 0 |",
		"| cached | 2 | 100.0% | 0.0% | 0.0% | 0.0% | 0.0% | 0.0% |",
		"| cached | 2 | 0.10 | 0.00 | 0.00 | 4.00 | 0.00 | 0.90 |",
		"| cached | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |",
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("보고에 %q가 없음:\n%s", want, got)
		}
	}
}

func TestReadRunsRejects(t *testing.T) {
	for name, c := range map[string][2]string{
		"모르는 결과":   {`"timeout_queue"`, `"slow"`},
		"모르는 단계":   {`"batch"`, `"pull"`},
		"단계 합이 김":  {`"batch":4000`, `"batch":9000`},
		"모르는 이미지":  {`"cached"`, `"warm"`},
		"첫 시도 없음":  {`"attempt":1`, `"attempt":2`},
		"JSON이 아님": {`{"round"`, `{round`},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.ReplaceAll(good, c[0], c[1])
			if bad == good {
				t.Fatal("바뀐 것이 없음")
			}
			if _, err := ReadRuns(strings.NewReader(bad)); err == nil {
				t.Error("오류가 나야 함")
			}
		})
	}
}
