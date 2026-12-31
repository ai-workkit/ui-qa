package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ai-workkit/ui-qa/guard"
	"github.com/ai-workkit/ui-qa/mutate"
	"github.com/ai-workkit/ui-qa/runner"
)

// mutateSpecCommand는 저장소 루트에서 실행한다. 커밋의 e2e/를 사본에 풀어 뒤집고 원래 파일은 고치지 않는다.
// 살아남은 것은 보고만 하고 0이다.
func mutateSpecCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mutate-spec", flag.ContinueOnError)
	flags.SetOutput(stderr)
	runID := flags.String("run", "", "실행 id")
	rev := flags.String("commit", "HEAD", "재려는 커밋")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 || !runIDPattern.MatchString(*runID) || *rev == "" {
		return usageError(stderr)
	}
	if !filepath.IsAbs(os.Getenv("UIQA_DEMO_BIN")) {
		_, _ = fmt.Fprintln(stderr, "UIQA_DEMO_BIN에 빌드한 데모 실행 파일의 절대 경로가 필요함")
		return exitUsage
	}
	commit, err := guard.ResolveCommit(ctx, ".", *rev)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "커밋을 찾지 못함: %q\n", err.Error())
		return exitUsage
	}
	files, err := guard.LoadCommit(ctx, ".", commit)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "e2e/를 읽지 못함: %q\n", err.Error())
		return exitUndecidable
	}

	dir := filepath.Join("out", *runID)
	result, err := mutate.MeasureSpec(ctx, mutate.SpecConfig{
		RunID: *runID, Commit: commit, Files: files, NodeModules: filepath.Join("e2e", "node_modules"),
		Work: filepath.Join(dir, "_spec"), Stdout: stdout, Stderr: stderr,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "측정하지 못함: %q\n", err.Error())
		return exitUndecidable
	}
	if err := runner.WriteNew(filepath.Join(dir, "mutation-spec.json"), result); err != nil {
		_, _ = fmt.Fprintf(stderr, "결과를 쓰지 못함: %q\n", err.Error())
		return exitStore
	}
	if err := runner.CreateFile(filepath.Join(dir, "mutation-spec.md"), []byte(mutate.SpecMarkdown(result))); err != nil {
		_, _ = fmt.Fprintf(stderr, "문서를 쓰지 못함: %q\n", err.Error())
		return exitStore
	}

	for _, row := range result.Rows {
		if row.Outcome == mutate.Survived {
			_, _ = fmt.Fprintf(stdout, "::warning::뒤집어도 통과: %s %q:%d\n", row.TC, row.File, row.Line)
		}
	}
	_, _ = fmt.Fprintf(stdout, "뒤집을 값 %d개, 살아남음 %d개, 확인 못 함 %d개, 불리지 않은 단언 %d개, 재지 않은 TC %d개\n",
		len(result.Rows), result.Count(mutate.Survived), result.Count(mutate.Undecidable), len(result.Unreached), len(result.NotPassed))
	if !result.Verified() {
		return exitUndecidable
	}
	return exitOK
}
