package main

import (
	"strings"
	"testing"
)

func TestMutateSpecCommandInput(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", "/")
	t.Setenv("UIQA_DEMO_BIN", "bin/demo")
	if code, _, stderr := exec("mutate-spec", "--run", "r1"); code != exitUsage || !strings.Contains(stderr, "UIQA_DEMO_BIN") {
		t.Errorf("상대 경로: %d %s", code, stderr)
	}
	t.Setenv("UIQA_DEMO_BIN", "/none/demo")
	if code, _, stderr := exec("mutate-spec", "--run", "r1"); code != exitUsage || !strings.Contains(stderr, "커밋을 찾지 못함") {
		t.Errorf("저장소 아님: %d %s", code, stderr)
	}
}
