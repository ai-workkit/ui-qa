package weekly

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/ui-qa/judge"
	"github.com/ai-workkit/ui-qa/runner"
	"github.com/ai-workkit/ui-qa/testcase"
	"github.com/ai-workkit/ui-qa/triage"
)

// TestMarkdownGolden은 고정 자료를 읽어 만든 보고가 testdata/want.md와 같은지 본다.
func TestMarkdownGolden(t *testing.T) {
	runs, excluded, err := triage.LoadWeek("testdata/runs", week)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := triage.LoadConfirmed("testdata/2026-W50.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cases, problems, err := testcase.Load("testdata/tc")
	if err != nil || len(problems) > 0 {
		t.Fatal(problems, err)
	}
	bugs, err := triage.LoadEnvBugs("testdata/environment.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Build(runs, excluded, confirmed, cases, bugs)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/want.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := Markdown(s); got != string(want) {
		t.Errorf("보고가 want.md와 다름:\n%s", got)
	}
}

func TestMarkdown(t *testing.T) {
	t.Run("zero_denominator", func(t *testing.T) {
		got := Markdown(Summary{Week: week})
		for _, row := range []string{"| flaky율(확정) |", "| 위반이 나온 실행 / 검사한 실행 |", "| 에이전트 TC 비율(approved 가운데 agent) |"} {
			if !strings.Contains(got, "\n"+row+" 자료 없음(0건) |\n") {
				t.Errorf("%s 줄이 다름:\n%s", row, got)
			}
		}
		if strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
			t.Error(got)
		}
	})
	t.Run("no_approved_runs", func(t *testing.T) {
		// seed만 돈 주에는 승인된 TC의 자료가 없다. 0건으로 적으면 실패가 없던 주로 읽힌다.
		got := Markdown(build(t, triage.Confirmed{}, run(t, "r1", runner.ModeSeed, judge.Pass)))
		for _, want := range []string{
			"| 실행 수(approved) | 0 |\n| seed 실행 | 1 |\n",
			"| TC 실행 수 | 자료 없음 |\n| 판정 pass | 자료 없음 |\n| 판정 fail | 자료 없음 |\n" +
				"| 판정 undecidable | 자료 없음 |\n| 판정 needs_check | 자료 없음 |\n",
			"| flaky율(확정) | 자료 없음(0건) |\n| 미확정 flaky 후보 | 자료 없음 |\n",
			"## 실패 원인 분포\n\n- 자료 없음(approved 실행 0건)\n\n## 환경 버그\n\n- 자료 없음(approved 실행 0건)\n\n## TC\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%q가 없음:\n%s", want, got)
			}
		}
	})
	t.Run("no_approved_runs_quiet_bug", func(t *testing.T) {
		got := Markdown(Summary{Week: week, EnvQuiet: []triage.EnvBug{{ID: "dns"}}})
		if !strings.Contains(got, "| <code>dns</code> | 고치지 않음 | 자료 없음 | 자료 없음 | - | - | 없음 |\n") {
			t.Error(got)
		}
	})
	t.Run("only_failed_to_report", func(t *testing.T) {
		// 결과를 남기지 못한 approved 실행은 실패 하나이고 TC 결과는 없다.
		r := run(t, "r1", runner.ModeApproved)
		r.Failures = []triage.Failure{{TC: triage.RunTC, Candidate: triage.Unclassified}}
		got := Markdown(build(t, triage.Confirmed{}, r))
		for _, want := range []string{"| TC 실행 수 | 자료 없음 |\n", "- 실패 1건(seed 실행 제외)\n", "| unclassified | - | 1 |\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%q가 없음:\n%s", want, got)
			}
		}
		// 결과가 없는 실행은 TC 실패가 아니라 flaky율을 막지 않는다.
		got = Markdown(build(t, triage.Confirmed{}, r, run(t, "r2", runner.ModeApproved, judge.Pass)))
		if !strings.Contains(got, "| flaky율(확정) | 0.0% (0/1) |\n") {
			t.Error(got)
		}
	})
	t.Run("no_failures", func(t *testing.T) {
		got := Markdown(build(t, triage.Confirmed{}, run(t, "r1", runner.ModeApproved, judge.Pass)))
		for _, want := range []string{"| 판정 fail | 0 |\n", "| flaky율(확정) | 0.0% (0/1) |\n| 미확정 flaky 후보 | 0 |\n", "- 실패 0건(seed 실행 제외)\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("%q가 없음:\n%s", want, got)
			}
		}
	})
	t.Run("nothing_confirmed", func(t *testing.T) {
		r := run(t, "r1", runner.ModeApproved, judge.Fail, judge.Pass)
		r.HasTriage, r.Failures = true, []triage.Failure{{TC: "demo-a", Candidate: triage.Product}}
		got := Markdown(build(t, triage.Confirmed{}, r))
		if !strings.Contains(got, "| flaky율(확정) | 자료 없음(확정 0건, 미확정 실패 1건) |\n| 미확정 flaky 후보 | 0 |\n") {
			t.Error(got)
		}
		confirmed := triage.Confirmed{Entries: []triage.Entry{{Run: "r1", TC: "demo-a", Cause: triage.Product}}}
		if got := Markdown(build(t, confirmed, r)); !strings.Contains(got, "| flaky율(확정) | 0.0% (0/2) |\n") {
			t.Error(got)
		}
	})
	t.Run("no_candidates", func(t *testing.T) {
		r := run(t, "r1", runner.ModeApproved, judge.Fail)
		r.Failures = []triage.Failure{{TC: "demo-a", Candidate: triage.Unclassified}}
		const note = "- 원인 후보(`triage.json`)를 남기지 않은 실행 1개. 그 실행의 실패는 unclassified로 셈\n"
		got := Markdown(build(t, triage.Confirmed{}, r))
		if !strings.Contains(got, "| 미확정 flaky 후보 | 자료 없음 |\n") || !strings.Contains(got, note) {
			t.Error(got)
		}
		// 후보가 있는 실행이 하나라도 있으면 그 수를 적고 빠진 실행을 함께 적는다.
		other := run(t, "r2", runner.ModeApproved, judge.Fail)
		other.HasTriage, other.Failures = true, []triage.Failure{{TC: "demo-a", Candidate: triage.Flaky}}
		got = Markdown(build(t, triage.Confirmed{}, r, other))
		if !strings.Contains(got, "| 미확정 flaky 후보 | 1 |\n") || !strings.Contains(got, note) {
			t.Error(got)
		}
	})
	t.Run("environment", func(t *testing.T) {
		at := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
		hits := []triage.EnvHit{{Run: "r1", TC: "demo-a", At: at}, {Run: "r2", TC: "demo-a", At: at.Add(2 * time.Hour), Confirmed: true}}
		fixed := func(d time.Duration) *triage.EnvBug { return &triage.EnvBug{ID: "b", FixedAt: at.Add(d)} }
		got := Markdown(Summary{Week: week, EnvUnlinked: hits[:1], EnvGroups: []triage.EnvGroup{
			{Key: "dns", Hits: hits}, {Key: "again", Bug: fixed(time.Hour), Hits: hits}, {Key: "done", Bug: fixed(3 * time.Hour), Hits: hits},
		}})
		const rest = " | 2 (1) | 1 | 2026-12-08 01:00 | 2026-12-08 03:00 | 없음 |\n"
		for _, want := range []string{
			"묶지 못한 실패 1건", "<code>dns</code> | 등록 안 됨" + rest,
			"<code>again</code> | 고친 뒤 다시 남(1번)" + rest, "<code>done</code> | 고침(고치기 전에 남)" + rest,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%q가 없음:\n%s", want, got)
			}
		}
	})
	t.Run("note_escaped", func(t *testing.T) {
		const note = "a|b\nc <img src=x> [링크](http://x) **굵게** _기울임_ `코드` ~~취소~~ \\| @name"
		got := Markdown(Summary{
			Week:    week,
			Entries: []triage.Entry{{Run: "r1", TC: "demo-a", Cause: triage.Product, Note: note}},
			Guard:   Guard{Codes: map[string]int{"x|<b>": 1}},
		})
		for _, want := range []string{
			"| r1 | demo-a | product | <code>a&#124;b c &lt;img src=x&gt; &#91;링크&#93;(http://x) " +
				"&#42;&#42;굵게&#42;&#42; &#95;기울임&#95; &#96;코드&#96; &#126;&#126;취소&#126;&#126; &#92;&#124; @name</code> |\n",
			"| 위반 코드 <code>x&#124;&lt;b&gt;</code> | 1 |\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%q가 없음:\n%s", want, got)
			}
		}
	})
}
