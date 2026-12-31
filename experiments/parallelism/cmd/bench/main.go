// Command bench는 로컬 쿠버네티스(kind)에서 동시 실행 수 실험을 준비하고 실행한다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ai-workkit/ui-qa/experiments/parallelism"
)

const usage = `사용법: bench up
       bench run --out <새 JSONL 파일> [--rounds 10] [--tests 16] [--timeout 15s] [--seed 65]
       bench report --in <JSONL 파일>
       bench down`

var errUsage = errors.New(usage)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	switch {
	case errors.Is(err, errUsage):
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch args[0] {
	case "up":
		if len(args) > 1 {
			return errUsage
		}
		return up(ctx, stdout)
	case "down":
		if len(args) > 1 {
			return errUsage
		}
		return down(ctx)
	case "report":
		in := flags.String("in", "", "")
		if flags.Parse(args[1:]) != nil || flags.NArg() > 0 || *in == "" {
			return errUsage
		}
		f, err := os.Open(*in)
		if err != nil {
			return err
		}
		runs, err := parallelism.ReadRuns(f)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		if len(runs) == 0 {
			return errors.New("실행이 0개")
		}
		_, err = io.WriteString(stdout, parallelism.Markdown(runs))
		return err
	case "run":
		var p plan
		out := flags.String("out", "", "")
		flags.IntVar(&p.rounds, "rounds", 10, "")
		flags.IntVar(&p.tests, "tests", 16, "")
		flags.DurationVar(&p.timeout, "timeout", 15*time.Second, "")
		flags.Uint64Var(&p.seed, "seed", 65, "")
		if flags.Parse(args[1:]) != nil || flags.NArg() > 0 || *out == "" || p.rounds < 1 || p.tests < 1 || p.timeout <= 0 {
			return errUsage
		}
		return measure(ctx, p, *out, stdout)
	}
	return errUsage
}
