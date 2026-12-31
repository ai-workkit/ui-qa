package parallelism

import "slices"

// Path는 첫 시도에서 가장 늦게 끝난 테스트까지 이어진 경로의 단계별 시간이다. 합은 Total과 같다.
type Path struct {
	Total  int64
	Phases map[Phase]int64
	Tests  []int // 앞에서 뒤로
}

// LongestPath는 가장 늦게 끝난 테스트에서 시작해, 자리를 비워 준 같은 작업자의 앞 테스트로 거슬러 간다.
// 작업자는 앞 테스트가 끝나야 다음 것을 시작하므로 이 경로를 줄여야 전체 시간이 줄어든다.
func LongestPath(r Run) Path {
	path := Path{Phases: map[Phase]int64{}}
	var first []Test
	for _, t := range r.Tests {
		if t.Attempt == 1 {
			first = append(first, t)
		}
	}
	if len(first) == 0 {
		return path
	}
	last := slices.MaxFunc(first, func(a, b Test) int { return int(a.End - b.End) })
	path.Total = last.End
	var explained int64
	for _, t := range first {
		if t.Worker != last.Worker || t.End > last.End {
			continue
		}
		path.Tests = append(path.Tests, t.Index)
		for p, ms := range t.Phases {
			path.Phases[p] += ms
			explained += ms
		}
	}
	path.Phases[Other] = path.Total - explained
	return path
}
