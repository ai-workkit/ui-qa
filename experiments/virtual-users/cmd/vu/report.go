package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"

	virtualusers "github.com/ai-workkit/ui-qa/experiments/virtual-users"
	"github.com/ai-workkit/ui-qa/runner"
	"github.com/ai-workkit/ui-qa/serverlog"
)

var blobPattern = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// report는 가상 고객의 기록과 실제 신호를 견줘 보고를 쓴다. 기준에 못 미쳐도 보고를 썼으면 오류가 아니다.
func report(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	runID := flags.String("run", "", "")
	virtualLog := flags.String("virtual-log", "", "")
	clicks := flags.String("clicks", "", "")
	actualLog := flags.String("log", "", "")
	if flags.Parse(args) != nil || flags.NArg() > 0 || !runIDPattern.MatchString(*runID) ||
		*virtualLog == "" || *clicks == "" || *actualLog == "" {
		return errUsage
	}
	out := filepath.Join("out", "virtual-users", *runID)
	recs, err := virtualusers.ReadRecords(out, *runID)
	if err != nil {
		return err
	}
	log, err := serverlog.Read(*virtualLog)
	if err != nil {
		return fmt.Errorf("%s: %w", *virtualLog, err)
	}
	virtual, err := virtualusers.VirtualSignals(recs, log)
	if err != nil {
		return err
	}
	events, err := virtualusers.ReadEvents(*clicks)
	if err != nil {
		return err
	}
	if log, err = serverlog.Read(*actualLog); err != nil {
		return fmt.Errorf("%s: %w", *actualLog, err)
	}
	actual, err := virtualusers.ActualSignals(events, log)
	if err != nil {
		return err
	}
	blockers, err := unfinished(recs)
	if err != nil {
		return err
	}
	criteria, err := criteriaOf(ctx, recs)
	if err != nil {
		blockers = append(blockers, err.Error())
	}
	text := virtualusers.Compare(*runID, virtual, actual, criteria, blockers).Markdown()
	if err := runner.CreateFile(filepath.Join(out, "report.md"), []byte(text)); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, text)
	return err
}

// unfinished는 끝까지 가지 못했거나 실행하지 않은 가상 고객이다. 남은 고객만으로 기준을 채웠다고 하지 않는다.
func unfinished(recs []virtualusers.Record) ([]string, error) {
	personas, err := virtualusers.Personas()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range recs {
		if !r.Finished() {
			out = append(out, fmt.Sprintf("%s: 중간에 멈춤(%s)", r.Persona, r.Outcome))
		}
	}
	for _, p := range personas {
		if !slices.ContainsFunc(recs, func(r virtualusers.Record) bool { return r.Persona == p.ID }) {
			out = append(out, p.ID+": 실행하지 않음")
		}
	}
	return out, nil
}

// criteriaOf는 실행 전에 커밋한 기준을 기록의 blob으로 읽는다. 결과를 본 뒤 바꾼 기준은 쓰지 않는다.
func criteriaOf(ctx context.Context, recs []virtualusers.Record) (virtualusers.Criteria, error) {
	blob := recs[0].Criteria
	if slices.ContainsFunc(recs, func(r virtualusers.Record) bool { return r.Criteria != blob }) {
		return virtualusers.Criteria{}, errors.New("가상 고객마다 기준 문서가 다름")
	}
	if !blobPattern.MatchString(blob) {
		return virtualusers.Criteria{}, fmt.Errorf("커밋한 기준 문서를 찾지 못함: 기록의 criteria가 %q", blob)
	}
	doc, err := runner.Command(ctx, "git", "cat-file", "blob", blob).Output()
	if err != nil {
		return virtualusers.Criteria{}, fmt.Errorf("커밋한 기준 문서를 찾지 못함: %s: %w", blob, err)
	}
	c, err := virtualusers.ParseCriteria(string(doc))
	if err != nil {
		return virtualusers.Criteria{}, fmt.Errorf("사전 기준을 정하지 않음: %w", err)
	}
	return c, nil
}
