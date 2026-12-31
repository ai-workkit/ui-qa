package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	virtualusers "github.com/ai-workkit/ui-qa/experiments/virtual-users"
)

// 값은 테스트용이다. 실제 기준은 사람이 정한다(#15).
const testCriteria = "# 테스트용\n\n```yaml\nmin_overlap: 0.75\nmax_funnel_diff: 0.25\n```\n"

// reportRepo는 fixture의 실행 r1이 있는 저장소로 옮긴다. 기록의 기준은 그때 커밋한 criteria다. 비면 커밋하지 않은 해시다.
func reportRepo(t *testing.T, criteria string, change func(string, *virtualusers.Record) bool) {
	t.Helper()
	fixtures, err := filepath.Abs("../../testdata")
	if err != nil {
		t.Fatal(err)
	}
	setup(t)
	blob := strings.Repeat("0", 40)
	if criteria != "" {
		write(t, criteriaPath, criteria)
		git(t, "add", ".")
		git(t, "commit", "-q", "-m", "b")
		out, err := exec.Command("git", "rev-parse", "HEAD:"+criteriaPath).Output()
		if err != nil {
			t.Fatal(err)
		}
		blob = strings.TrimSpace(string(out))
	}
	recs, err := virtualusers.ReadRecords(filepath.Join(fixtures, "virtual"), "r1")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		r.Criteria = blob
		if change != nil && !change(r.Persona, &r) {
			continue
		}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		write(t, "out/virtual-users/r1/"+r.Persona+".json", string(data))
	}
	for _, name := range []string{"clicks.jsonl", "server.jsonl", "virtual-server.jsonl"} {
		data, err := os.ReadFile(filepath.Join(fixtures, name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, name, string(data))
	}
}

func runReport(t *testing.T) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := run(t.Context(), []string{"report", "--run", "r1", "--virtual-log", "virtual-server.jsonl", "--clicks", "clicks.jsonl", "--log", "server.jsonl"}, &stdout, nil)
	return stdout.String(), err
}

func TestReport(t *testing.T) {
	for name, c := range map[string]struct {
		criteria string
		change   func(string, *virtualusers.Record) bool
		want     string // 맨 앞의 판정
		reason   string
	}{
		"met":         {testCriteria, nil, "**사전 기준 충족**", ""},
		"not_met":     {strings.Replace(testCriteria, "0.75", "0.9", 1), nil, "**결과는 가설** - 기준 미달", "겹침률 75.0%, 기준 90.0% 이상"},
		"no_criteria": {"", nil, "**결과는 가설** - 판정 안 함", "커밋한 기준 문서를 찾지 못함"},
		"blank":       {"나중에 정함\n", nil, "**결과는 가설** - 판정 안 함", "사전 기준을 정하지 않음"},
		"not_a_hash":  {testCriteria, func(_ string, r *virtualusers.Record) bool { r.Criteria = "HEAD:" + criteriaPath; return true }, "**결과는 가설** - 판정 안 함", "커밋한 기준 문서를 찾지 못함"},
		"interrupted": {testCriteria, func(p string, r *virtualusers.Record) bool {
			if p == "in-a-hurry" {
				r.Outcome = virtualusers.ModelError
			}
			return true
		}, "**결과는 가설** - 판정 안 함", "in-a-hurry: 중간에 멈춤(model_error)"},
		"not_run": {testCriteria, func(p string, _ *virtualusers.Record) bool { return p != "in-a-hurry" }, "**결과는 가설** - 판정 안 함", "in-a-hurry: 실행하지 않음"},
		"two_criteria": {testCriteria, func(p string, r *virtualusers.Record) bool {
			if p == "in-a-hurry" {
				r.Criteria = strings.Repeat("0", 40)
			}
			return true
		}, "**결과는 가설** - 판정 안 함", "가상 고객마다 기준 문서가 다름"},
	} {
		t.Run(name, func(t *testing.T) {
			reportRepo(t, c.criteria, c.change)
			out, err := runReport(t)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, c.want) || !strings.Contains(out, c.reason) {
				t.Errorf("%q나 %q가 없음\n%s", c.want, c.reason, out)
			}
			saved, err := os.ReadFile("out/virtual-users/r1/report.md")
			if err != nil || string(saved) != out {
				t.Errorf("저장한 보고가 다름: %v", err)
			}
		})
	}
}

// 결과를 본 뒤 기준을 바꿔도 실행 전에 커밋한 기준으로 판정한다.
func TestReportUsesCriteriaOfTheRun(t *testing.T) {
	reportRepo(t, strings.Replace(testCriteria, "0.75", "0.9", 1), nil)
	write(t, criteriaPath, testCriteria)
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "느슨하게")
	if out, err := runReport(t); err != nil || !strings.Contains(out, "기준 미달") {
		t.Errorf("%v\n%s", err, out)
	}
	if _, err := runReport(t); !errors.Is(err, os.ErrExist) {
		t.Errorf("있는 보고를 덮음: %v", err)
	}
}

func TestReportUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"report"},
		{"report", "--run", "../r1", "--virtual-log", "a", "--clicks", "a", "--log", "a"},
		{"report", "--run", "r1", "--virtual-log", "a", "--clicks", "a"},
		{"report", "--run", "r1", "--virtual-log", "a", "--clicks", "a", "--log", "a", "b"},
	} {
		if err := run(t.Context(), args, nil, nil); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}
