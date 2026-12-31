package virtualusers

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Criteria는 사람이 실행 전에 criteria.md에 적은 채택 기준이다. 정하지 않은 값은 nil이다.
type Criteria struct {
	MinOverlap    *float64 `yaml:"min_overlap"`     // 겹침률이 이 값 이상. 0~1
	MaxFunnelDiff *float64 `yaml:"max_funnel_diff"` // 깔때기 단계마다 비율의 차이가 이 값 이하. 0~1
}

// ParseCriteria는 criteria.md의 yaml 블록 하나를 읽는다. 두 값을 모두 정하지 않았으면 오류다.
func ParseCriteria(doc string) (Criteria, error) {
	var blocks []string
	var block *strings.Builder
	for line := range strings.Lines(doc) {
		switch text := strings.TrimSpace(line); {
		case block == nil && text == "```yaml":
			block = &strings.Builder{}
		case block != nil && text == "```":
			blocks = append(blocks, block.String())
			block = nil
		case block != nil:
			block.WriteString(line)
		}
	}
	if len(blocks) != 1 || block != nil {
		return Criteria{}, errors.New("값을 적은 yaml 블록이 하나가 아님")
	}
	var c Criteria
	if err := yaml.Load([]byte(blocks[0]), &c, yaml.WithKnownFields()); err != nil {
		return Criteria{}, err
	}
	for name, v := range map[string]*float64{"min_overlap": c.MinOverlap, "max_funnel_diff": c.MaxFunnelDiff} {
		if v == nil || !(*v >= 0 && *v <= 1) { // NaN도 거부한다
			return Criteria{}, fmt.Errorf("%s를 0~1로 정하지 않음", name)
		}
	}
	return c, nil
}

// Verdict는 사전 기준과 견준 결과다.
type Verdict string

const (
	Met       Verdict = "기준 충족"
	NotMet    Verdict = "기준 미달"
	Undecided Verdict = "판정 안 함"
)

// Comparison은 가상과 실제 신호를 견준 것이다.
type Comparison struct {
	RunID           string
	Virtual, Actual Signals
	Shared          int // 양쪽에 다 있는 자리 수
	Verdict         Verdict
	Reasons         []string // 충족이 아닌 까닭
}

// Compare는 겹침률과 깔때기 차이를 c와 견준다. blockers가 있으면 판정하지 않는다.
func Compare(runID string, virtual, actual Signals, c Criteria, blockers []string) Comparison {
	r := Comparison{RunID: runID, Virtual: virtual, Actual: actual, Verdict: Undecided, Reasons: blockers}
	for p := range virtual.Places {
		if actual.Places[p] > 0 {
			r.Shared++
		}
	}
	if len(virtual.Places) == 0 {
		r.Reasons = append(r.Reasons, "가상 고객이 헤맨 자리가 없어 겹침률을 정할 수 없음")
	}
	if len(r.Reasons) > 0 {
		return r
	}
	const epsilon = 1e-9 // 나눗셈의 오차로 경계의 판정이 바뀌지 않게 한다
	if overlap := ratio(r.Shared, len(virtual.Places)); overlap < *c.MinOverlap-epsilon {
		r.Reasons = append(r.Reasons, fmt.Sprintf("겹침률 %s, 기준 %s 이상", percent(overlap), percent(*c.MinOverlap)))
	}
	for i, stage := range Stages {
		if diff := r.diff(i); diff > *c.MaxFunnelDiff+epsilon {
			r.Reasons = append(r.Reasons, fmt.Sprintf("%s 차이 %s, 기준 %s 이하", stage.Name, points(diff), points(*c.MaxFunnelDiff)))
		}
	}
	r.Verdict = Met
	if len(r.Reasons) > 0 {
		r.Verdict = NotMet
	}
	return r
}

func (r Comparison) diff(stage int) float64 {
	return math.Abs(ratio(r.Virtual.Reached[stage], r.Virtual.Sessions) - ratio(r.Actual.Reached[stage], r.Actual.Sessions))
}

func ratio(n, of int) float64  { return float64(n) / float64(of) }
func percent(f float64) string { return fmt.Sprintf("%.1f%%", f*100) }
func points(f float64) string  { return fmt.Sprintf("%.1f%%p", f*100) }
func share(n, of int) string {
	if of == 0 {
		return "없음(0개)"
	}
	return fmt.Sprintf("%s (%d/%d)", percent(ratio(n, of)), n, of)
}

// Markdown은 사람이 읽는 보고다. 기준을 채우지 않았으면 맨 앞에 가설이라고 적는다.
func (r Comparison) Markdown() string {
	var b strings.Builder
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p("# 가상 고객과 실제 신호 대조: %s\n", r.RunID)
	if r.Verdict == Met {
		p("**사전 기준 충족**\n")
	} else {
		p("**결과는 가설** - %s\n", r.Verdict)
		for _, reason := range r.Reasons {
			p("- %s", cell(reason))
		}
		p("")
	}
	p("실제 신호는 합성 사용자 세션에서 모은 것. 실제 고객의 행동과 맞는지는 이 보고로 알 수 없음\n")
	p("## 헤맨 자리 겹침\n")
	p("- 겹침률(가상 자리 가운데 실제에도 있는 것): %s", share(r.Shared, len(r.Virtual.Places)))
	p("- 실제 자리 가운데 가상이 찾은 것: %s\n", share(r.Shared, len(r.Actual.Places)))
	p("| 자리 | 가상 고객 %d명 | 실제 세션 %d개 | 겹침 |", r.Virtual.Sessions, r.Actual.Sessions)
	p("|---|---|---|---|")
	all := map[Place]int{}
	maps.Copy(all, r.Virtual.Places)
	maps.Copy(all, r.Actual.Places)
	places := slices.SortedFunc(maps.Keys(all), func(a, b Place) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Target.Role, b.Target.Role), cmp.Compare(a.Target.Name, b.Target.Name))
	})
	for _, place := range places {
		mark := ""
		if r.Virtual.Places[place] > 0 && r.Actual.Places[place] > 0 {
			mark = "예"
		}
		where := place.Kind + " " + place.Path
		if place.Kind == RepeatClick {
			where += " " + place.Target.Role + " 「" + place.Target.Name + "」"
		}
		p("| %s | %d | %d | %s |", cell(where), r.Virtual.Places[place], r.Actual.Places[place], mark)
	}
	p("\n## 깔때기 단계별 차이\n")
	p("| 단계 | 가상 | 실제 | 차이 |")
	p("|---|---|---|---|")
	for i, stage := range Stages {
		diff := "없음"
		if r.Virtual.Sessions > 0 {
			diff = points(r.diff(i))
		}
		p("| %s | %s | %s | %s |", stage.Name, share(r.Virtual.Reached[i], r.Virtual.Sessions), share(r.Actual.Reached[i], r.Actual.Sessions), diff)
	}
	return b.String()
}

// cell은 표와 목록 한 칸에 넣을 글이다. 가상 고객의 기록에 든 화면의 이름이 보고의 틀을 깨지 못하게 한다.
func cell(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ", "<", "&lt;", "[", `\[`).Replace(s)
}
