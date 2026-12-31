package mutate

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ai-workkit/ui-qa/guard"
	"github.com/ai-workkit/ui-qa/heal"
	"github.com/ai-workkit/ui-qa/report"
	"github.com/ai-workkit/ui-qa/runner"
)

// spec의 expect를 뒤집는 계약은 docs/design/v0.2.md의 「spec 단언 뒤집기」.

//go:embed spec/fixtures.ts
var specFixtures []byte

const (
	testsDir         = "e2e/tests"
	fixturesFile     = testsDir + "/fixtures.ts"
	originalFixtures = testsDir + "/fixtures.original.ts"
)

// 판정 불가의 이유.
const (
	reasonNotUsed       = "not_used"       // 뒤집은 값이 단언에 들어가지 않음
	reasonOtherFailure  = "other_failure"  // 원래 값도 통과하지 않는 화면에서 실패함
	reasonUnstable      = "unstable"       // 다시 돌린 결과가 다름
	reasonUnsupported   = "unsupported"    // 뒤집을 문자열이 없는 단언
	reasonControlFailed = "control_failed" // 뒤집지 않은 실행이 통과하지 않음
)

// SpecRow는 spec 단언의 값 하나를 뒤집은 결과다.
type SpecRow struct {
	TC      string  `json:"tc"`
	File    string  `json:"file"` // tests/ 기준
	Line    int     `json:"line"`
	Matcher string  `json:"matcher"`
	Value   int     `json:"value"` // 배열이면 몇 번째 값인지
	Before  string  `json:"before"`
	After   string  `json:"after"`
	Outcome Outcome `json:"outcome"`
	Reason  string  `json:"reason,omitempty"` // Undecidable의 이유
	Runs    int     `json:"runs"`
}

// Place는 spec의 한 줄이다.
type Place struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// SpecReport는 spec 단언을 뒤집은 결과다.
type SpecReport struct {
	RunID     string    `json:"run_id"`
	Commit    string    `json:"commit"`
	Version   string    `json:"playwright"`
	Controls  int       `json:"controls"` // 통과한 뒤집지 않은 실행
	Rows      []SpecRow `json:"rows"`
	Unreached []Place   `json:"unreached"`  // 뒤집지 않은 실행에서 불리지 않은 단언
	NotPassed []string  `json:"not_passed"` // 뒤집기 전에 통과하지 않아 재지 않은 TC
}

// SpecConfig는 재려는 e2e/와 그 작업 사본의 자리다.
type SpecConfig struct {
	RunID, Commit  string
	Files          guard.Files // Commit의 e2e/
	NodeModules    string
	Work           string // 새로 만드는 폴더
	Stdout, Stderr io.Writer
}

type flip struct {
	Call  int `json:"call"`
	Value int `json:"value"`
}

// specLine은 spec/fixtures.ts가 남기는 한 줄이다. kind는 call, flipped, caught다.
type specLine struct {
	Kind    string   `json:"kind"`
	Call    int      `json:"call"`
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Column  int      `json:"column"`
	Matcher string   `json:"matcher"`
	Values  []string `json:"values"` // 뒤집을 수 없으면 nil
	Value   int      `json:"value"`
	Before  string   `json:"before"`
	After   string   `json:"after"`
}

// attempt는 TC 하나를 한 번 돌린 결과다. 둘 다 거짓이면 시간 초과나 테스트 밖의 실패다.
type attempt struct {
	passed, failed bool
	lines          []specLine
}

// player는 작업 사본에서 테스트를 하나씩 돌린다.
type player interface {
	tests(ctx context.Context) (report.Report, error)
	// play는 f가 nil이면 뒤집지 않고 돌린다.
	play(ctx context.Context, t report.Test, f *flip) (attempt, error)
}

// MeasureSpec은 작업 사본에서 spec의 단언 값을 하나씩 뒤집어 실행한다. 원래 e2e/는 읽기만 한다.
func MeasureSpec(ctx context.Context, cfg SpecConfig) (SpecReport, error) {
	assertions := map[string][]int{}
	for name, content := range cfg.Files {
		if file, ok := strings.CutPrefix(name, testsDir+"/"); ok && path.Ext(name) == ".ts" {
			lines, err := guard.AssertionLines(content)
			if err != nil {
				return SpecReport{}, fmt.Errorf("%s: %w", name, err)
			}
			assertions[file] = lines
		}
	}
	files := maps.Clone(cfg.Files)
	if _, ok := files[fixturesFile]; !ok {
		return SpecReport{}, fmt.Errorf("%s가 없음", fixturesFile)
	}
	files[originalFixtures], files[fixturesFile] = files[fixturesFile], specFixtures
	if err := heal.Unpack(cfg.Work, files, cfg.NodeModules); err != nil {
		return SpecReport{}, err
	}
	out, err := measureSpec(ctx, &specCopy{cfg: cfg, greps: map[string]string{}}, assertions)
	out.RunID, out.Commit = cfg.RunID, cfg.Commit
	return out, err
}

func measureSpec(ctx context.Context, p player, assertions map[string][]int) (SpecReport, error) {
	listed, err := p.tests(ctx)
	if err != nil {
		return SpecReport{}, err
	}
	out := SpecReport{Version: listed.Version, Rows: []SpecRow{}, Unreached: []Place{}, NotPassed: []string{}}
	seen := map[string]bool{}
	reached := map[Place]map[int]bool{}
	for _, t := range listed.Tests {
		if t.TC == "" || seen[t.TC] {
			return SpecReport{}, fmt.Errorf("tc 주석이 하나가 아니거나 겹침: %q", t.Title)
		}
		seen[t.TC] = true
		before, err := control(ctx, p, t)
		if err != nil {
			return SpecReport{}, err
		}
		if !before.passed {
			out.NotPassed = append(out.NotPassed, t.TC)
			continue
		}
		out.Controls++
		rows, err := flipAll(ctx, p, t, before.lines, reached)
		if err != nil {
			return SpecReport{}, err
		}
		after, err := control(ctx, p, t)
		if err != nil {
			return SpecReport{}, err
		}
		if after.passed {
			out.Controls++
		} else {
			// 뒤집지 않아도 실패하게 됐으면 앞의 실패가 뒤집은 값 때문인지 알 수 없다.
			for i := range rows {
				rows[i].Outcome, rows[i].Reason = Undecidable, reasonControlFailed
			}
		}
		out.Rows = append(out.Rows, rows...)
	}
	out.Unreached = append(out.Unreached, unreached(assertions, reached)...)
	return out, nil
}

// control은 뒤집지 않고 돌린다. 부하로 한 번 실패할 수 있어 한 번 더 돌린다.
func control(ctx context.Context, p player, t report.Test) (attempt, error) {
	a, err := p.play(ctx, t, nil)
	if err != nil || a.passed {
		return a, err
	}
	return p.play(ctx, t, nil)
}

func flipAll(ctx context.Context, p player, t report.Test, calls []specLine, reached map[Place]map[int]bool) ([]SpecRow, error) {
	var rows []SpecRow
	for _, c := range calls {
		at := Place{c.File, c.Line}
		if reached[at] == nil {
			reached[at] = map[int]bool{}
		}
		reached[at][c.Column] = true
		row := SpecRow{TC: t.TC, File: c.File, Line: c.Line, Matcher: c.Matcher}
		if c.Values == nil {
			row.Outcome, row.Reason = Undecidable, reasonUnsupported
			rows = append(rows, row)
			continue
		}
		for i, value := range c.Values {
			row.Value, row.Before = i, value
			measured, err := flipOne(ctx, p, t, c, row)
			if err != nil {
				return nil, err
			}
			rows = append(rows, measured)
		}
	}
	return rows, nil
}

// flipOne은 잡지 못한 것을 한 번 더 돌려 부하로 흔들린 결과를 가린다.
func flipOne(ctx context.Context, p player, t report.Test, c specLine, row SpecRow) (SpecRow, error) {
	run := func() error {
		a, err := p.play(ctx, t, &flip{c.Call, row.Value})
		row.Runs++
		row.Outcome, row.Reason, row.After = classify(a, c, row)
		return err
	}
	if err := run(); err != nil || row.Outcome == Detected {
		return row, err
	}
	first := row.Outcome
	if err := run(); err != nil {
		return row, err
	}
	// 판정 불가 뒤의 Detected는 받는다. 원래 값이 통과한 화면에서 뒤집은 값만 실패했다는 증거가 있다.
	if first != row.Outcome && (first == Survived || row.Outcome == Survived) {
		row.Outcome, row.Reason = Undecidable, reasonUnstable
	}
	return row, nil
}

// classify는 뒤집은 값이 쓰였는지부터 본다. 쓰이지 않았으면 통과해도 약한 단언이 아니다.
func classify(a attempt, c specLine, row SpecRow) (Outcome, string, string) {
	i := slices.IndexFunc(a.lines, func(l specLine) bool {
		return l.Kind == "flipped" && l.Call == c.Call && l.Value == row.Value && l.Before == row.Before &&
			l.File == c.File && l.Line == c.Line && l.After != l.Before
	})
	caught := slices.ContainsFunc(a.lines, func(l specLine) bool { return l.Kind == "caught" && l.Call == c.Call })
	switch {
	case i < 0:
		return Undecidable, reasonNotUsed, ""
	case a.passed:
		return Survived, "", a.lines[i].After
	case a.failed && caught:
		return Detected, "", a.lines[i].After
	default:
		return Undecidable, reasonOtherFailure, a.lines[i].After
	}
}

// unreached는 소스에는 있는데 불리지 않은 단언의 줄이다. 한 줄에 여럿이면 열로 센다.
func unreached(assertions map[string][]int, reached map[Place]map[int]bool) []Place {
	var out []Place
	for file, lines := range assertions {
		for _, line := range slices.Compact(slices.Clone(lines)) {
			want := 0
			for _, l := range lines {
				if l == line {
					want++
				}
			}
			if at := (Place{file, line}); len(reached[at]) < want {
				out = append(out, at)
			}
		}
	}
	slices.SortFunc(out, func(a, b Place) int { return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line)) })
	return out
}

// specCopy는 작업 사본의 Playwright다. 실행마다 새 실행 id를 써서 데모 서버와 기록을 나눈다.
type specCopy struct {
	cfg   SpecConfig
	greps map[string]string // TC id별 --grep 식
	runs  int
}

func (s *specCopy) cli(env ...string) runner.CLI {
	s.runs++
	return runner.CLI{
		Dir: filepath.Join(s.cfg.Work, "e2e"), RunID: fmt.Sprintf("spec-%d", s.runs), Env: env,
		Stdout: s.cfg.Stdout, Stderr: s.cfg.Stderr,
	}
}

func (s *specCopy) tests(ctx context.Context) (report.Report, error) {
	r, err := s.cli().List(ctx, "")
	if err == nil && len(r.Errors) > 0 {
		err = fmt.Errorf("테스트 목록의 오류: %q", r.Errors)
	}
	return r, err
}

func (s *specCopy) play(ctx context.Context, t report.Test, f *flip) (attempt, error) {
	grep, ok := s.greps[t.TC]
	if !ok {
		var err error
		if grep, err = runner.Confirm(ctx, s.cli(), []report.Test{t}); err != nil {
			return attempt{}, err
		}
		s.greps[t.TC] = grep
	}
	value, err := json.Marshal(f) // nil이면 null이고 뒤집지 않는다
	if err != nil {
		return attempt{}, err
	}
	cli := s.cli("UIQA_FLIP=" + string(value))
	exitOK, err := cli.Test(ctx, grep)
	if err != nil {
		return attempt{}, err
	}
	raw := filepath.Join(s.cfg.Work, "out", cli.RunID, "_raw")
	r, problems, err := report.Load(filepath.Join(raw, "report.json"))
	if err != nil {
		return attempt{}, err
	}
	var a attempt
	if len(problems) == 0 && len(r.Tests) == 1 {
		a.passed = exitOK && r.Tests[0].Status == "passed"
		a.failed = r.Tests[0].Status == "failed"
	}
	a.lines, err = readSpecLines(filepath.Join(raw, "flips.jsonl"))
	return a, err
}

// readSpecLines는 기록이 없으면 빈 목록이다. 단언을 부르기 전에 끝난 실행에는 파일이 없다.
func readSpecLines(name string) ([]specLine, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []specLine
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, len(data)+1)
	for lines.Scan() {
		var l specLine
		if err := json.Unmarshal(lines.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, l)
	}
	return out, lines.Err()
}
