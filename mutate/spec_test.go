package mutate

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ai-workkit/ui-qa/guard"
	"github.com/ai-workkit/ui-qa/report"
)

// scripted는 정해진 순서로 답하는 player다. TC 하나("aa")에 단언 하나, 값 하나가 있다.
type scripted struct {
	controls, flips []attempt // 마지막 것을 되풀이한다
	seen            []flip
}

var title = specLine{Kind: "call", File: "a.spec.ts", Line: 5, Column: 9, Matcher: "toHaveTitle", Values: []string{"상점"}}

func (s *scripted) tests(context.Context) (report.Report, error) {
	return report.Report{Version: "1", Tests: []report.Test{{TC: "aa"}}}, nil
}

func (s *scripted) play(_ context.Context, _ report.Test, f *flip) (attempt, error) {
	from := &s.controls
	if f != nil {
		s.seen = append(s.seen, *f)
		from = &s.flips
	}
	a := (*from)[0]
	if len(*from) > 1 {
		*from = (*from)[1:]
	}
	return a, nil
}

func flippedLine(change func(*specLine)) specLine {
	l := specLine{Kind: "flipped", File: "a.spec.ts", Line: 5, Column: 9, Before: "상점", After: "상점_mutated"}
	if change != nil {
		change(&l)
	}
	return l
}

func TestMeasureSpec(t *testing.T) {
	var (
		used     = flippedLine(nil)
		caught   = specLine{Kind: "caught"}
		ok       = attempt{passed: true, lines: []specLine{title}}
		broken   = attempt{failed: true, lines: []specLine{title}}
		detected = attempt{failed: true, lines: []specLine{title, used, caught}}
		survived = attempt{passed: true, lines: []specLine{title, used}}
		other    = attempt{failed: true, lines: []specLine{title, used}}
	)
	for name, c := range map[string]struct {
		controls, flips []attempt
		outcome         Outcome
		reason          string
		runs            int
	}{
		"detected":              {[]attempt{ok}, []attempt{detected}, Detected, "", 1},
		"survived":              {[]attempt{ok}, []attempt{survived}, Survived, "", 2},
		"not_used":              {[]attempt{ok}, []attempt{ok}, Undecidable, reasonNotUsed, 2},
		"other_failure":         {[]attempt{ok}, []attempt{other}, Undecidable, reasonOtherFailure, 2},
		"timed_out":             {[]attempt{ok}, []attempt{{lines: detected.lines}}, Undecidable, reasonOtherFailure, 2},
		"flaky_then_detected":   {[]attempt{ok}, []attempt{other, detected}, Detected, "", 2},
		"survived_then_failed":  {[]attempt{ok}, []attempt{survived, detected}, Undecidable, reasonUnstable, 2},
		"failed_then_survived":  {[]attempt{ok}, []attempt{other, survived}, Undecidable, reasonUnstable, 2},
		"control_retried":       {[]attempt{broken, ok}, []attempt{detected}, Detected, "", 1},
		"control_after_retried": {[]attempt{ok, broken, ok}, []attempt{detected}, Detected, "", 1},
		"control_after_failed":  {[]attempt{ok, broken}, []attempt{detected}, Undecidable, reasonControlFailed, 1},
		"other_line":            {[]attempt{ok}, []attempt{{passed: true, lines: []specLine{flippedLine(func(l *specLine) { l.Line = 6 })}}}, Undecidable, reasonNotUsed, 2},
		"other_before":          {[]attempt{ok}, []attempt{{passed: true, lines: []specLine{flippedLine(func(l *specLine) { l.Before = "가게" })}}}, Undecidable, reasonNotUsed, 2},
		"same_value":            {[]attempt{ok}, []attempt{{passed: true, lines: []specLine{flippedLine(func(l *specLine) { l.After = l.Before })}}}, Undecidable, reasonNotUsed, 2},
		"caught_elsewhere": {[]attempt{ok}, []attempt{{failed: true, lines: []specLine{used, {Kind: "caught", Call: 1}}}},
			Undecidable, reasonOtherFailure, 2},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := measureSpec(t.Context(), &scripted{controls: c.controls, flips: c.flips}, map[string][]int{"a.spec.ts": {5}})
			if err != nil || len(got.Rows) != 1 || len(got.Unreached) != 0 {
				t.Fatalf("measureSpec() = %+v, %v", got, err)
			}
			if row := got.Rows[0]; row.Outcome != c.outcome || row.Reason != c.reason || row.Runs != c.runs {
				t.Errorf("row = %+v", row)
			}
			if got.Verified() != (c.outcome != Undecidable) {
				t.Errorf("Verified() = %v", got.Verified())
			}
		})
	}

	t.Run("control_failed", func(t *testing.T) {
		p := &scripted{controls: []attempt{broken}, flips: []attempt{detected}}
		got, err := measureSpec(t.Context(), p, nil)
		if err != nil || len(got.Rows) != 0 || len(p.seen) != 0 || !reflect.DeepEqual(got.NotPassed, []string{"aa"}) || got.Verified() {
			t.Errorf("measureSpec() = %+v, %v, 뒤집기 %v", got, err, p.seen)
		}
	})
	t.Run("every_value", func(t *testing.T) {
		two := title
		two.Call, two.Values = 1, []string{"가", "나"}
		none := title
		none.Call, none.Values = 2, nil
		p := &scripted{controls: []attempt{{passed: true, lines: []specLine{title, two, none}}}, flips: []attempt{ok}}
		got, err := measureSpec(t.Context(), p, nil)
		if want := []flip{{0, 0}, {0, 0}, {1, 0}, {1, 0}, {1, 1}, {1, 1}}; err != nil || !reflect.DeepEqual(p.seen, want) {
			t.Errorf("뒤집기 %v, %v, want %v", p.seen, err, want)
		}
		if last := got.Rows[len(got.Rows)-1]; len(got.Rows) != 4 || last.Reason != reasonUnsupported || last.Outcome != Undecidable {
			t.Errorf("rows = %+v", got.Rows)
		}
	})
	t.Run("unreached", func(t *testing.T) {
		// 5번 줄에는 단언이 둘인데 하나만 불렸다.
		got, err := measureSpec(t.Context(), &scripted{controls: []attempt{ok}, flips: []attempt{detected}},
			map[string][]int{"a.spec.ts": {5, 5, 8}, "b.spec.ts": {2}})
		want := []Place{{"a.spec.ts", 5}, {"a.spec.ts", 8}, {"b.spec.ts", 2}}
		if err != nil || !reflect.DeepEqual(got.Unreached, want) || got.Verified() {
			t.Errorf("Unreached = %v, %v", got.Unreached, err)
		}
	})
}

func TestSpecMarkdown(t *testing.T) {
	got := SpecMarkdown(SpecReport{
		RunID: "r1", Controls: 2,
		Rows: []SpecRow{
			{TC: "aa", File: "a.spec.ts", Line: 5, Matcher: "toHaveText", Before: "a|b", After: "a|b_mutated", Outcome: Survived, Runs: 2},
			{TC: "aa", File: "a.spec.ts", Line: 6, Matcher: "toBeVisible", Outcome: Undecidable, Reason: reasonUnsupported},
		},
		Unreached: []Place{{"a.spec.ts", 9}}, NotPassed: []string{"bb"},
	})
	for _, want := range []string{
		"뒤집을 값 2개: 잡음 0, 살아남음 1, 확인 못 함 1\n",
		"| TC | 단언 | 원래 | 뒤집은 값 | 돌린 수 |\n|---|---|---|---|---|\n| aa | a.spec.ts:5 `toHaveText` | a\\|b | a\\|b_mutated | 2 |\n\n### 확인",
		"| aa | a.spec.ts:6 `toBeVisible` |  |  | unsupported |\n- 불리지 않은 단언: a.spec.ts:9\n- 뒤집지 않아도 통과하지 않은 TC: bb\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q가 없음:\n%s", want, got)
		}
	}
}

// TestMeasureSpecChromium은 약한 단언을 넣은 시험 묶음을 실제 브라우저로 돌린다.
// UIQA_BROWSER=1과 UIQA_DEMO_BIN, e2e/node_modules가 필요하다.
func TestMeasureSpecChromium(t *testing.T) {
	if os.Getenv("UIQA_BROWSER") != "1" {
		t.Skip("UIQA_BROWSER=1이 아님")
	}
	all, err := guard.LoadCommit(t.Context(), "..", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	files := maps.Clone(all)
	// 저장소의 spec 대신 시험 묶음만 돌린다.
	maps.DeleteFunc(files, func(name string, _ []byte) bool { return strings.HasSuffix(name, ".spec.ts") })
	weak, err := os.ReadFile("testdata/spec/tests/weak.spec.ts")
	if err != nil {
		t.Fatal(err)
	}
	files["e2e/tests/weak.spec.ts"] = weak
	got, err := MeasureSpec(t.Context(), SpecConfig{
		RunID: "weak", Files: files, NodeModules: "../e2e/node_modules",
		Work: filepath.Join(t.TempDir(), "work"), Stdout: t.Output(), Stderr: t.Output(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(SpecMarkdown(got))
	type key struct {
		tc      string
		value   int
		outcome Outcome
		reason  string
	}
	var rows []key
	for _, r := range got.Rows {
		rows = append(rows, key{r.TC, r.Value, r.Outcome, r.Reason})
	}
	want := []key{
		{"spec-strong", 0, Detected, ""}, {"spec-strong", 1, Detected, ""}, {"spec-strong", 2, Detected, ""}, {"spec-strong", 0, Detected, ""},
		{"spec-swallowed", 0, Survived, ""},
		{"spec-unreached", 0, Detected, ""},
		{"spec-brief", 0, Undecidable, reasonOtherFailure},
		{"spec-no-value", 0, Undecidable, reasonUnsupported}, {"spec-no-value", 0, Undecidable, reasonUnsupported},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %+v", rows)
	}
	if len(got.Unreached) != 1 || got.Unreached[0] != (Place{"weak.spec.ts", 19}) || len(got.NotPassed) != 0 {
		t.Errorf("Unreached = %v, NotPassed = %v", got.Unreached, got.NotPassed)
	}
}
