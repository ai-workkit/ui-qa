// Command vu는 가상 고객 실험을 실행하고(#16) 실제 신호와 대조한다(#17). 저장소 루트에서 실행한다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ai-workkit/bot-record/record"

	"github.com/ai-workkit/ui-qa/demo"
	virtualusers "github.com/ai-workkit/ui-qa/experiments/virtual-users"
	"github.com/ai-workkit/ui-qa/runner"
	"github.com/ai-workkit/ui-qa/runrecord"
)

const (
	usage = `사용법: vu run --run <실행 id> --provider <이름> --model <이름> --model-addr 127.0.0.1:<포트>
              --demo-addr 127.0.0.1:<포트> [--persona <id>]
        vu report --run <실행 id> --virtual-log <가상 실행의 서버 로그>
              --clicks <클릭 기록> --log <클릭을 모은 서버의 로그>`
	dir          = "experiments/virtual-users/"
	criteriaPath = dir + "criteria.md"
)

var (
	errUsage     = errors.New(usage)
	errUndecided = errors.New("실험 기준을 아직 커밋하지 않음: " + criteriaPath)
	runIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
)

// browser는 닫을 수 있는 virtualusers.Browser다.
type browser interface {
	virtualusers.Browser
	Close() error
}

type startBrowser func(ctx context.Context, demoAddr, testID string) (browser, error)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, func(ctx context.Context, addr, testID string) (browser, error) {
		return virtualusers.StartChromium(ctx, dir+"browser.ts", addr, testID)
	})
	stop()
	switch {
	case errors.Is(err, errUsage), errors.Is(err, errUndecided), errors.Is(err, virtualusers.ErrExternalModel):
		fmt.Fprintln(os.Stderr, "vu:", err)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "vu:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer, start startBrowser) error {
	if len(args) > 0 && args[0] == "report" {
		return report(ctx, args[1:], stdout)
	}
	if len(args) == 0 || args[0] != "run" {
		return errUsage
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	runID := flags.String("run", "", "")
	provider := flags.String("provider", "", "")
	name := flags.String("model", "", "")
	modelAddr := flags.String("model-addr", "", "")
	demoAddr := flags.String("demo-addr", "", "")
	only := flags.String("persona", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() > 0 || !runIDPattern.MatchString(*runID) {
		return errUsage
	}
	model, err := virtualusers.NewLocalModel(*provider, *name, *modelAddr)
	if err != nil {
		return err
	}
	if err := demo.CheckAddr(*demoAddr); err != nil {
		return err
	}
	personas, err := virtualusers.Personas()
	if err != nil {
		return err
	}
	if *only != "" {
		personas = slices.DeleteFunc(personas, func(p virtualusers.Persona) bool { return p.ID != *only })
		if len(personas) == 0 {
			return fmt.Errorf("persona %q가 없음", *only)
		}
	}
	commit, criteria, err := committed(ctx)
	if err != nil {
		return err
	}
	out := filepath.Join("out", "virtual-users", *runID)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	// 같은 실행 id를 다시 쓰면 서버 로그의 test_id가 섞인다.
	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}
	var errs []error
	for _, p := range personas {
		rec := virtualusers.Record{
			RunID: *runID, BotVersion: commit, Criteria: criteria, Provider: *provider, RequestModel: *name,
		}
		rec, err := visit(ctx, p, model, start, *demoAddr, rec)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.ID, err))
		}
		if rec.Outcome == "" { // 브라우저를 띄우지 못해 남길 기록이 없다
			break
		}
		if err := save(out, rec); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if _, err := fmt.Fprintf(stdout, "%s: %s, 단계 %d개\n", p.ID, rec.Outcome, len(rec.Steps)); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

// visit는 새 브라우저로 p를 한 번 실행한다.
func visit(ctx context.Context, p virtualusers.Persona, model *virtualusers.LocalModel, start startBrowser, demoAddr string, rec virtualusers.Record) (virtualusers.Record, error) {
	b, err := start(ctx, demoAddr, virtualusers.TestID(rec.RunID, p.ID))
	if err != nil {
		return rec, err
	}
	rec, err = virtualusers.Run(ctx, p, model, b, rec, time.Now)
	return rec, errors.Join(err, b.Close())
}

func save(out string, rec virtualusers.Record) error {
	path := filepath.Join(out, rec.Persona+".json")
	span, err := rec.Span(path)
	if err != nil {
		return err
	}
	if err := runner.WriteNew(path, rec); err != nil {
		return err
	}
	return runrecord.Append(filepath.Join(out, "spans.jsonl"), []record.Span{span})
}

// committed는 지금 커밋과 거기 든 기준 문서의 blob이다. 기준 문서가 없거나 커밋하지 않은 변경이 있으면 오류다.
func committed(ctx context.Context) (commit, criteria string, err error) {
	blob, err := runner.Command(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD:"+criteriaPath).Output()
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", errUndecided, err)
	}
	head, err := runner.Command(ctx, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", "", err
	}
	status, err := runner.Command(ctx, "git", "status", "--porcelain").Output()
	if err != nil {
		return "", "", err
	}
	if len(status) > 0 {
		return "", "", fmt.Errorf("커밋하지 않은 변경이 있음:\n%s", status)
	}
	return strings.TrimSpace(string(head)), strings.TrimSpace(string(blob)), nil
}
