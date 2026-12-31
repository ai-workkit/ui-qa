package mutate

import (
	"fmt"
	"slices"
	"strings"
)

// Verified는 모든 단언을 뒤집어 잡음과 살아남음 가운데 하나로 가렸는지다.
func (r SpecReport) Verified() bool {
	return len(r.Rows) > 0 && len(r.NotPassed) == 0 && len(r.Unreached) == 0 && r.Count(Undecidable) == 0
}

// Count는 결과가 o인 값의 수다.
func (r SpecReport) Count(o Outcome) int {
	n := 0
	for _, row := range r.Rows {
		if row.Outcome == o {
			n++
		}
	}
	return n
}

// SpecMarkdown은 약한 단언, 확인하지 못한 것, 뒤집은 값 전체를 쓴다.
func SpecMarkdown(r SpecReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## spec 단언 뒤집기 %s\n\n- 뒤집을 값 %d개: 잡음 %d, 살아남음 %d, 확인 못 함 %d\n- 뒤집지 않은 실행: 통과 %d번\n",
		r.RunID, len(r.Rows), r.Count(Detected), r.Count(Survived), r.Count(Undecidable), r.Controls)

	b.WriteString("\n### 약한 단언(뒤집어도 통과)\n\n")
	table := func(title string, last func(SpecRow) string, keep ...Outcome) {
		header := false
		for _, row := range r.Rows {
			if !slices.Contains(keep, row.Outcome) {
				continue
			}
			if !header {
				fmt.Fprintf(&b, "| TC | 단언 | 원래 | 뒤집은 값 | %s |\n|---|---|---|---|---|\n", title)
				header = true
			}
			fmt.Fprintf(&b, "| %s | %s:%d `%s` | %s | %s | %s |\n",
				row.TC, row.File, row.Line, row.Matcher, cell(row.Before), cell(row.After), last(row))
		}
		if !header {
			b.WriteString("- 없음\n")
		}
	}
	table("돌린 수", func(row SpecRow) string { return fmt.Sprint(row.Runs) }, Survived)
	b.WriteString("\n### 확인 못 함\n\n")
	table("이유", func(row SpecRow) string { return row.Reason }, Undecidable)
	for _, p := range r.Unreached {
		fmt.Fprintf(&b, "- 불리지 않은 단언: %s:%d\n", p.File, p.Line)
	}
	for _, tc := range r.NotPassed {
		fmt.Fprintf(&b, "- 뒤집지 않아도 통과하지 않은 TC: %s\n", tc)
	}
	b.WriteString("\n### 뒤집은 값 전체\n\n")
	table("결과", func(row SpecRow) string { return string(row.Outcome) }, Detected, Survived, Undecidable)
	return b.String()
}
