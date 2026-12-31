package weekly

import (
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"

	"github.com/ai-workkit/ui-qa/triage"
)

const approvalNote = "위반 수에는 사람이 `단언-승인`으로 승인한 변경도 들어감. 이 job은 승인 여부를 모름."

// HTML 태그 사이의 글도 Markdown으로 읽혀 링크와 이미지가 될 수 있어 문자 참조로 바꾼다.
var escaper = strings.NewReplacer(
	"\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ",
	"|", "&#124;", "[", "&#91;", "]", "&#93;",
	"*", "&#42;", "_", "&#95;", "`", "&#96;", "~", "&#126;", `\`, "&#92;",
)

// cell은 사람이 쓴 글이나 파일에서 읽은 글을 표 칸에 넣을 모양으로 바꾼다.
// code 요소 안에서는 주소와 @이름이 링크가 되지 않는다.
func cell(text string) string {
	return "<code>" + escaper.Replace(html.EscapeString(text)) + "</code>"
}

// ratio는 백분율과 분자, 분모다.
func ratio(n, total int) string {
	if total == 0 {
		return noData + "(0건)"
	}
	return fmt.Sprintf("%.1f%% (%d/%d)", float64(n)*100/float64(total), n, total)
}

// noData는 잰 것이 없는 칸이다. 0으로 적으면 재서 0이 나온 것과 구분되지 않는다.
const noData = "자료 없음"

// count는 잰 것이 있을 때만 수를 쓴다.
func count(n int, measured bool) string {
	if !measured {
		return noData
	}
	return fmt.Sprint(n)
}

// noApproved는 approved 실행이 하나도 없는지다. 결과를 남기지 못한 approved 실행은 실패로 세므로 Total이 0이 아니다.
func (s Summary) noApproved() bool {
	return s.Runs == 0 && s.Causes.Total == 0 && len(s.Entries)+len(s.EnvGroups)+len(s.EnvUnlinked) == 0
}

// flakyRate는 실패가 있는데 하나도 확정하지 않았으면 비율을 내지 않는다. 확정 전의 0%는 flaky가 없다는 뜻이 아니다.
func (s Summary) flakyRate() string {
	pending := 0
	for _, u := range s.Pending {
		if u.TC != triage.RunTC {
			pending++
		}
	}
	confirmed := slices.ContainsFunc(s.Entries, func(e triage.Entry) bool { return e.TC != triage.RunTC })
	if s.TCRuns > 0 && pending > 0 && !confirmed {
		return fmt.Sprintf("%s(확정 0건, 미확정 실패 %d건)", noData, pending)
	}
	return ratio(s.FlakyTCs, s.TCRuns)
}

// Markdown은 보고서를 쓴다. run id, TC id는 LoadWeek와 LoadConfirmed가 읽은 값이다.
func Markdown(s Summary) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("# 화면 QA 주간 보고 %s", s.Week)
	line("")
	line("- 기간: %s부터 %s 전까지(UTC)", s.Week.End().AddDate(0, 0, -7).Format("2006-01-02"),
		s.Week.End().Format("2006-01-02"))
	line("- 사람이 내려받은 실행만 셈")

	line("\n## 실행\n")
	line("| 항목 | 값 |")
	line("|---|---|")
	line("| 실행 수(approved) | %d |", s.Runs)
	line("| seed 실행 | %d |", s.SeedRuns)
	line("| 결과를 남기지 못한 실행 | %d |", s.NoResults)
	line("| selection.json이 없는 폴더 | %d |", s.Excluded)
	line("| TC 실행 수 | %s |", count(s.TCRuns, s.Runs > 0))
	for _, v := range verdicts {
		line("| 판정 %s | %s |", v, count(s.Verdicts[v], s.Runs > 0))
	}
	line("| flaky율(확정) | %s |", s.flakyRate())
	line("| 미확정 flaky 후보 | %s |", count(s.Causes.Pending[triage.Flaky], s.Runs > 0 && (s.NoTriage == 0 || s.Triaged > 0)))

	line("\n## 단언 보호\n")
	line("| 항목 | 값 |")
	line("|---|---|")
	line("| 위반이 나온 실행 / 검사한 실행 | %s |", ratio(s.Guard.Violated, s.Guard.Checked))
	line("| 검사하지 않은 실행 | %d |", s.Guard.NotRun)
	for _, code := range slices.Sorted(maps.Keys(s.Guard.Codes)) {
		line("| 위반 코드 %s | %d |", cell(code), s.Guard.Codes[code])
	}
	line("\n%s", approvalNote)

	causes(&b, s)
	environment(&b, s)

	line("\n## TC\n")
	line("- 보고를 만든 때의 `tc/` 기준")
	line("")
	line("| 항목 | 값 |")
	line("|---|---|")
	line("| 에이전트 TC 비율(approved 가운데 agent) | %s |", ratio(s.ApprovedAgent, s.ApprovedAll))
	line("| draft TC | %d |", s.Drafts)
	return b.String()
}

func causes(b *strings.Builder, s Summary) {
	line := func(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }
	line("\n## 실패 원인 분포\n")
	if s.noApproved() {
		line("- %s(approved 실행 0건)", noData)
		return
	}
	line("- 실패 %d건(seed 실행 제외)", s.Causes.Total)
	if s.NoTriage > 0 {
		line("- 원인 후보(`triage.json`)를 남기지 않은 실행 %d개. 그 실행의 실패는 unclassified로 셈", s.NoTriage)
	}
	line("")
	line("| 원인 | 확정 | 미확정 후보 |")
	line("|---|---|---|")
	for _, c := range triage.Causes {
		confirmed := fmt.Sprint(s.Causes.Confirmed[c])
		if c == triage.Unclassified {
			confirmed = "-"
		}
		line("| %s | %s | %d |", c, confirmed, s.Causes.Pending[c])
	}
	if len(s.Entries) > 0 {
		line("\n### 확정한 실패\n")
		line("| run | tc | 원인 | note |")
		line("|---|---|---|---|")
		for _, e := range s.Entries {
			line("| %s | %s | %s | %s |", e.Run, e.TC, e.Cause, cell(e.Note))
		}
	}
	if len(s.Pending) > 0 {
		line("\n### 확정하지 않은 실패\n")
		line("| run | tc | 후보 |")
		line("|---|---|---|")
		for _, u := range s.Pending {
			line("| %s | %s | %s |", u.Run, u.TC, u.Candidate)
		}
	}
}

// environment는 환경 버그를 적는다. 확정 전인 실패도 넣어 환경 문제가 확정을 기다리는 동안 숨지 않게 한다.
func environment(b *strings.Builder, s Summary) {
	line := func(format string, args ...any) { fmt.Fprintf(b, format+"\n", args...) }
	line("\n## 환경 버그\n")
	if s.noApproved() {
		line("- %s(approved 실행 0건)", noData)
		if len(s.EnvQuiet) == 0 {
			return
		}
	}
	line("- 환경 탓으로 확정했거나 환경 규칙이 맞은 실패를 버그별로 묶음. 등록하지 않은 것은 같은 증상으로 묶음")
	if !s.noApproved() {
		line("- 버그도 증상도 몰라 묶지 못한 실패 %d건", len(s.EnvUnlinked))
	}
	if len(s.EnvGroups)+len(s.EnvQuiet) == 0 {
		return
	}
	line("")
	line("| 버그 | 상태 | 횟수(확정) | TC 수 | 처음 | 마지막 | 이슈 |")
	line("|---|---|---|---|---|---|---|")
	issue := func(url string) string {
		if url == "" {
			return "없음"
		}
		return "<" + url + ">"
	}
	for _, g := range s.EnvGroups {
		confirmed := 0
		for _, h := range g.Hits {
			if h.Confirmed {
				confirmed++
			}
		}
		state, link := "등록 안 됨", ""
		if g.Bug != nil {
			link = g.Bug.Issue
			switch n := g.AfterFix(); {
			case g.Bug.FixedAt.IsZero():
				state = "고치지 않음"
			case n > 0:
				state = fmt.Sprintf("고친 뒤 다시 남(%d번)", n)
			default:
				state = "고침(고치기 전에 남)"
			}
		}
		line("| %s | %s | %d (%d) | %d | %s | %s | %s |", cell(g.Key), state, len(g.Hits), confirmed, len(g.TCs()),
			g.First().UTC().Format("2006-01-02 15:04"), g.Last().UTC().Format("2006-01-02 15:04"), issue(link))
	}
	for _, q := range s.EnvQuiet {
		hits, tcs := "0 (0)", "0"
		if s.noApproved() {
			hits, tcs = noData, noData
		}
		line("| %s | 고치지 않음 | %s | %s | - | - | %s |", cell(q.ID), hits, tcs, issue(q.Issue))
	}
}
