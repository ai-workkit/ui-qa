package virtualusers

import (
	"os"
	"strings"
	"testing"
)

func value(f float64) *float64 { return &f }

func TestParseCriteria(t *testing.T) {
	const block = "# 기준\n\n```yaml\nmin_overlap: 0.25\nmax_funnel_diff: 0\n```\n"
	c, err := ParseCriteria(block)
	if err != nil || *c.MinOverlap != 0.25 || *c.MaxFunnelDiff != 0 {
		t.Errorf("%+v, %v", c, err)
	}
	for name, doc := range map[string]string{
		"empty":     "",
		"prose":     "겹침률은 나중에 정함\n",
		"blank":     strings.Replace(block, " 0.25", "", 1),
		"one_value": strings.Replace(block, "max_funnel_diff: 0\n", "", 1),
		"range":     strings.Replace(block, "0.25", "25", 1),
		"negative":  strings.Replace(block, "0.25", "-0.1", 1),
		"nan":       strings.Replace(block, "0.25", ".nan", 1),
		"typo":      strings.Replace(block, "min_overlap", "min_overlapp", 1),
		"two":       block + block,
		"open":      strings.TrimSuffix(block, "```\n"),
	} {
		if c, err := ParseCriteria(doc); err == nil {
			t.Errorf("%s: 정한 기준으로 받음 %+v", name, c)
		}
	}
}

// 값은 모두 테스트용이다. 실제 기준은 사람이 정한다(#15).
func TestCompare(t *testing.T) {
	virtual, actual := fixtures(t) // 겹침률 3/4, 깔때기 차이는 25, 25, 16.7, 8.3%p
	none := Signals{Sessions: 1, Reached: []int{1, 1, 1, 1}}
	for name, c := range map[string]struct {
		criteria Criteria
		virtual  Signals
		blockers []string
		want     Verdict
	}{
		"met":         {Criteria{value(0.75), value(0.25)}, virtual, nil, Met},
		"low_overlap": {Criteria{value(0.76), value(0.25)}, virtual, nil, NotMet},
		"far_funnel":  {Criteria{value(0.75), value(0.24)}, virtual, nil, NotMet},
		"undecided":   {Criteria{}, virtual, []string{"기준 없음"}, Undecided},
		// 헤맨 자리가 없으면 겹침률을 나눌 수 없다. 0%나 100%로 보지 않는다.
		"no_places": {Criteria{value(0), value(1)}, none, nil, Undecided},
	} {
		got := Compare("r1", c.virtual, actual, c.criteria, c.blockers)
		if got.Verdict != c.want || (len(got.Reasons) == 0) != (c.want == Met) {
			t.Errorf("%s: %s %q, want %s", name, got.Verdict, got.Reasons, c.want)
		}
		head, _, _ := strings.Cut(got.Markdown(), "\n## ")
		if strings.Contains(head, "결과는 가설") != (c.want != Met) {
			t.Errorf("%s: 가설 표시가 다름\n%s", name, head)
		}
	}
}

// 0.8과 0.6의 차이는 부동소수점으로 0.2보다 조금 크다.
func TestCompareAllowsExactDiff(t *testing.T) {
	place := map[Place]int{{Kind: Exit, Path: "/"}: 1}
	virtual := Signals{Sessions: 5, Reached: []int{4, 4, 4, 4}, Places: place}
	actual := Signals{Sessions: 5, Reached: []int{3, 3, 3, 3}, Places: place}
	if got := Compare("r1", virtual, actual, Criteria{value(1), value(0.2)}, nil); got.Verdict != Met {
		t.Errorf("%s %q", got.Verdict, got.Reasons)
	}
}

func TestMarkdownGolden(t *testing.T) {
	virtual, actual := fixtures(t)
	got := Compare("r1", virtual, actual, Criteria{}, []string{"사전 기준을 정하지 않음"}).Markdown()
	want, err := os.ReadFile("testdata/report.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("보고\n%s", got)
	}
}
