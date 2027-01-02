package judge

import (
	"fmt"
	"slices"

	"github.com/ai-workkit/ui-qa/pageerror"
)

const (
	codePageError       = "page_error"
	codeTraceUnreadable = "trace_unreadable"

	maxPageErrors      = 5
	maxPageErrorDetail = 200
)

// PageErrors는 TC 하나의 trace에서 읽은 오류다. Err가 있으면 오류가 있었는지 모른다.
type PageErrors struct {
	Errors []pageerror.Error
	Err    error
}

// AddPageErrors는 화면에서 난 오류를 판정에 더한다. 사람이 정한 기대값이 아니므로 실패로 만들지 않는다.
// 이미 실패한 TC에는 단서로 이유만 붙인다. 통과를 더 좋게 바꾸는 길은 없다.
func (run *Run) AddPageErrors(found map[string]PageErrors) {
	for i := range run.Results {
		r := &run.Results[i]
		p, ok := found[r.TC]
		if !ok || r.ScreenStatus == "skipped" {
			continue
		}
		settled := r.Verdict == Fail || r.Verdict == Undecidable
		if p.Err != nil {
			if !settled {
				r.Verdict = Undecidable
				r.Reasons = slices.Insert(r.Reasons, 0, Reason{Code: codeTraceUnreadable, Detail: p.Err.Error()})
			}
			continue
		}
		if len(p.Errors) > 0 && r.Verdict == Pass {
			r.Verdict = NeedsCheck
		}
		r.Reasons = append(r.Reasons, pageErrorReasons(p.Errors)...)
	}
}

// pageErrorReasons는 같은 오류를 하나로 세고 maxPageErrors 가지까지만 싣는다.
func pageErrorReasons(errs []pageerror.Error) []Reason {
	var kinds []pageerror.Error
	count := map[pageerror.Error]int{}
	for _, e := range errs {
		if count[e] == 0 {
			kinds = append(kinds, e)
		}
		count[e]++
	}
	var reasons []Reason
	for i, e := range kinds {
		if i == maxPageErrors {
			reasons = append(reasons, Reason{Code: codePageError, Detail: fmt.Sprintf("그 밖에 %d가지", len(kinds)-i)})
			break
		}
		detail := e.String()
		if text := []rune(detail); len(text) > maxPageErrorDetail {
			detail = string(text[:maxPageErrorDetail]) + "...(잘림)"
		}
		if count[e] > 1 {
			detail += fmt.Sprintf(" %d번", count[e])
		}
		reasons = append(reasons, Reason{Code: codePageError, Detail: detail})
	}
	return reasons
}
