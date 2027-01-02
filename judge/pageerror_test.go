package judge

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ai-workkit/ui-qa/pageerror"
)

func codes(r Result) []string {
	out := []string{}
	for _, reason := range r.Reasons {
		out = append(out, reason.Code)
	}
	return out
}

func TestAddPageErrors(t *testing.T) {
	thrown := PageErrors{Errors: []pageerror.Error{{Name: "TypeError", Message: "x"}}}
	unread := PageErrors{Err: errors.New("못 읽음")}
	before := func(v Verdict, codes ...string) Result {
		r := Result{TC: "a", ScreenStatus: "passed", Verdict: v, Reasons: []Reason{}}
		for _, c := range codes {
			r.Reasons = append(r.Reasons, Reason{Code: c})
		}
		return r
	}
	skipped := before(Fail, codeSkipped)
	skipped.ScreenStatus = "skipped"
	for name, c := range map[string]struct {
		in    Result
		found PageErrors
		want  Verdict
		codes []string
	}{
		"pass_clean":        {before(Pass), PageErrors{}, Pass, []string{}},
		"pass_error":        {before(Pass), thrown, NeedsCheck, []string{codePageError}},
		"pass_unread":       {before(Pass), unread, Undecidable, []string{codeTraceUnreadable}},
		"check_error":       {before(NeedsCheck, codeNoExpectation), thrown, NeedsCheck, []string{codeNoExpectation, codePageError}},
		"check_unread":      {before(NeedsCheck, codeNoExpectation), unread, Undecidable, []string{codeTraceUnreadable, codeNoExpectation}},
		"fail_error":        {before(Fail, codeMissing), thrown, Fail, []string{codeMissing, codePageError}},
		"fail_unread":       {before(Fail, codeMissing), unread, Fail, []string{codeMissing}},
		"undecidable_error": {before(Undecidable, codeLogEmpty), thrown, Undecidable, []string{codeLogEmpty, codePageError}},
		"skipped":           {skipped, unread, Fail, []string{codeSkipped}},
	} {
		t.Run(name, func(t *testing.T) {
			run := Run{Results: []Result{c.in}}
			run.AddPageErrors(map[string]PageErrors{"a": c.found})
			if got := run.Results[0]; got.Verdict != c.want || !slices.Equal(codes(got), c.codes) {
				t.Fatalf("%s %v, want %s %v", got.Verdict, codes(got), c.want, c.codes)
			}
		})
	}
}

func TestPageErrorReasons(t *testing.T) {
	same := pageerror.Error{Message: strings.Repeat("가", maxPageErrorDetail+1)}
	errs := []pageerror.Error{same, same}
	for _, m := range []string{"b", "c", "d", "e", "f", "g"} {
		errs = append(errs, pageerror.Error{Message: m})
	}
	got := pageErrorReasons(errs)
	if len(got) != maxPageErrors+1 || got[maxPageErrors].Detail != "그 밖에 2가지" {
		t.Fatalf("reasons = %+v", got)
	}
	if want := strings.Repeat("가", maxPageErrorDetail) + "...(잘림) 2번"; got[0].Detail != want {
		t.Fatalf("detail = %q", got[0].Detail)
	}
}
