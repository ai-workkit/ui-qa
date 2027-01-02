package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ai-workkit/ui-qa/judge"
)

// traceZip은 화면의 오류가 하나 든 trace다.
func traceZip(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create("1-trace.trace")
	if err == nil {
		_, err = f.Write([]byte(`{"type":"context-options","playwrightVersion":"1.66.1"}
{"type":"event","method":"pageError","params":{"error":{"error":{"name":"Error","message":"::error::x"}}}}`))
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// passWithTrace는 기대값까지 맞는 TC 하나의 보고서에 trace 첨부를 붙인다.
func passWithTrace(t *testing.T, path string) {
	t.Helper()
	judgeRun(t, openLine, spec{"demo-open", "passed"})
	writeFile(t, "e2e/expect/demo-open.yaml", openExpect)
	if path == "" {
		return
	}
	writeFile(t, path, traceZip(t))
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	attached, err := json.Marshal([]any{map[string]any{"name": "trace", "contentType": "application/zip", "path": abs}})
	if err != nil {
		t.Fatal(err)
	}
	report, err := os.ReadFile("out/r1/_raw/report.json")
	if err != nil {
		t.Fatal(err)
	}
	status := []byte(`"status":"passed"`)
	writeFile(t, "out/r1/_raw/report.json",
		string(bytes.Replace(report, status, append([]byte(`"attachments":`+string(attached)+`,`), status...), 1)))
}

func TestJudgeCommandPageErrors(t *testing.T) {
	const inside = "out/r1/_raw/artifacts/a/trace.zip"
	for name, c := range map[string]struct {
		path    string
		args    []string
		code    int
		verdict judge.Verdict
		reason  string
	}{
		"off":     {inside, nil, exitOK, judge.Pass, ""},
		"on":      {inside, []string{"--page-errors"}, exitOK, judge.NeedsCheck, "page_error"},
		"missing": {"", []string{"--page-errors"}, exitUndecidable, judge.Undecidable, "trace_unreadable"},
		"outside": {"elsewhere/trace.zip", []string{"--page-errors"}, exitUndecidable, judge.Undecidable, "trace_unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			passWithTrace(t, c.path)
			var stdout, stderr bytes.Buffer
			code := judgeCommand(t.Context(), append([]string{"--run", "r1"}, c.args...), &stdout, &stderr)
			r := readResults(t).Results[0]
			if code != c.code || r.Verdict != c.verdict || reasonCodes(r.Reasons) != c.reason {
				t.Fatalf("종료 %d, %s %+v\n%s", code, r.Verdict, r.Reasons, stderr.String())
			}
			// 화면에서 온 글이 CI 로그의 명령이 되면 안 된다.
			if bytes.Contains(stdout.Bytes(), []byte("::error::")) || bytes.Contains(stderr.Bytes(), []byte("\n::error::")) {
				t.Fatalf("화면의 글이 그대로 나옴: %s%s", stdout.String(), stderr.String())
			}
		})
	}
}
