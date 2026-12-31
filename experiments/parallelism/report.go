package parallelism

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type condition struct {
	image       Image
	concurrency int
}

func group(runs []Run) (keys []condition, by map[condition][]Run) {
	by = map[condition][]Run{}
	for _, r := range runs {
		k := condition{r.Image, r.Concurrency}
		by[k] = append(by[k], r)
	}
	keys = slices.SortedFunc(maps.Keys(by), func(a, b condition) int {
		return cmp.Or(cmp.Compare(a.image, b.image), cmp.Compare(a.concurrency, b.concurrency))
	})
	return keys, by
}

// median은 짝수 개면 가운데 두 값의 평균이다.
func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	s := slices.Sorted(slices.Values(values))
	return (s[(len(s)-1)/2] + s[len(s)/2]) / 2
}

func seconds(ms int64) string { return fmt.Sprintf("%.1f", float64(ms)/1000) }

func percent(n, total int64) string {
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", float64(n)*100/float64(total))
}

// Markdown은 조건별 표를 쓴다.
func Markdown(runs []Run) string {
	keys, by := group(runs)
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }

	line("### 전체 시간과 실패율\n")
	line("| 이미지 | 동시 실행 수 | 실행 | 전체 시간 중앙값(초) | 가장 느린 값(초) | 다시 실행 포함 중앙값(초) | 실패한 테스트 | 실패가 나온 실행 | 다시 실행해도 실패 |")
	line("|---|---|---|---|---|---|---|---|---|")
	for _, k := range keys {
		var total, withRerun []int64
		var tests, failed, badRuns, stillFailed int64
		for _, r := range by[k] {
			var end, all int64
			bad := false
			for _, t := range r.Tests {
				all = max(all, t.End)
				if t.Attempt == 2 {
					if t.Outcome != Passed {
						stillFailed++
					}
					continue
				}
				end = max(end, t.End)
				tests++
				if t.Outcome != Passed {
					failed++
					bad = true
				}
			}
			if bad {
				badRuns++
			}
			total, withRerun = append(total, end), append(withRerun, all)
		}
		line("| %s | %d | %d | %s | %s | %s | %s (%d/%d) | %d | %d |", k.image, k.concurrency, len(by[k]),
			seconds(median(total)), seconds(slices.Max(total)), seconds(median(withRerun)),
			percent(failed, tests), failed, tests, badRuns, stillFailed)
	}

	line("\n### 가장 긴 경로에서 단계가 차지하는 비율\n")
	line("- 조건 안의 모든 실행을 더해 나눈 값")
	line("")
	header := "| 이미지 | 동시 실행 수 |"
	for _, p := range Phases {
		header += " " + string(p) + " |"
	}
	line("%s\n|---|---|%s", header, strings.Repeat("---|", len(Phases)))
	for _, k := range keys {
		sum := map[Phase]int64{}
		var total int64
		for _, r := range by[k] {
			p := LongestPath(r)
			total += p.Total
			for phase, ms := range p.Phases {
				sum[phase] += ms
			}
		}
		row := fmt.Sprintf("| %s | %d |", k.image, k.concurrency)
		for _, p := range Phases {
			row += " " + percent(sum[p], total) + " |"
		}
		line("%s", row)
	}

	line("\n### 통과한 테스트 하나의 단계별 중앙값(초)\n")
	line("%s\n|---|---|%s", header, strings.Repeat("---|", len(Phases)))
	for _, k := range keys {
		values := map[Phase][]int64{}
		for _, r := range by[k] {
			for _, t := range r.Tests {
				if t.Attempt != 1 || t.Outcome != Passed {
					continue
				}
				rest := t.End - t.Start
				for _, p := range Phases[:len(Phases)-1] {
					values[p] = append(values[p], t.Phases[p])
					rest -= t.Phases[p]
				}
				values[Other] = append(values[Other], rest)
			}
		}
		row := fmt.Sprintf("| %s | %d |", k.image, k.concurrency)
		for _, p := range Phases {
			if len(values[p]) == 0 {
				row += " - |"
				continue
			}
			row += " " + fmt.Sprintf("%.2f", float64(median(values[p]))/1000) + " |"
		}
		line("%s", row)
	}

	line("\n### 첫 시도의 실패 종류\n")
	header = "| 이미지 | 동시 실행 수 |"
	for _, o := range outcomes[1:] {
		header += " " + string(o) + " |"
	}
	line("%s\n|---|---|%s", header, strings.Repeat("---|", len(outcomes)-1))
	for _, k := range keys {
		count := map[Outcome]int{}
		for _, r := range by[k] {
			for _, t := range r.Tests {
				if t.Attempt == 1 {
					count[t.Outcome]++
				}
			}
		}
		row := fmt.Sprintf("| %s | %d |", k.image, k.concurrency)
		for _, o := range outcomes[1:] {
			row += fmt.Sprintf(" %d |", count[o])
		}
		line("%s", row)
	}
	return b.String()
}
