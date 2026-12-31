package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	virtualusers "github.com/ai-workkit/ui-qa/experiments/virtual-users"
)

// fakeBrowser는 요소가 없는 화면 하나다.
type fakeBrowser struct{}

func (fakeBrowser) Do(context.Context, virtualusers.Command) (virtualusers.Screen, error) {
	return virtualusers.Screen{Path: "/"}, nil
}
func (fakeBrowser) Close() error { return nil }

func git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
}

// setup은 기준 문서가 없는 저장소로 옮기고, 부른 횟수를 세는 모델 서버의 주소를 돌려준다.
func setup(t *testing.T) (addr string, calls *int) {
	t.Helper()
	t.Chdir(t.TempDir())
	git(t, "init", "-q")
	write(t, ".gitignore", "/out/\n")
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "a")
	calls = new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*calls++
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"action\":\"give_up\",\"reason\":\"누를 것이 없다\"}"}}]}`)
	}))
	t.Cleanup(server.Close)
	return strings.TrimPrefix(server.URL, "http://"), calls
}

func vu(t *testing.T, provider, modelAddr, demoAddr string) (started int, err error) {
	t.Helper()
	err = run(t.Context(), []string{"run", "--run", "r1", "--provider", provider, "--model", "small", "--model-addr", modelAddr, "--demo-addr", demoAddr},
		io.Discard, func(context.Context, string, string) (browser, error) {
			started++
			return fakeBrowser{}, nil
		})
	return started, err
}

func TestRunRefuses(t *testing.T) {
	addr, calls := setup(t)
	write(t, criteriaPath, "기준\n")
	for name, c := range map[string]struct {
		provider, modelAddr, demoAddr string
		want                          error
	}{
		"external_provider": {"anthropic", addr, "127.0.0.1:1", virtualusers.ErrExternalModel},
		"external_address":  {"ollama", "203.0.113.5:80", "127.0.0.1:1", virtualusers.ErrExternalModel},
		"external_demo":     {"ollama", addr, "203.0.113.5:80", nil},
		// 기준 문서가 있어도 커밋하지 않았으면 실행하지 않는다.
		"criteria": {"ollama", addr, "127.0.0.1:1", errUndecided},
	} {
		started, err := vu(t, c.provider, c.modelAddr, c.demoAddr)
		if err == nil || c.want != nil && !errors.Is(err, c.want) || started > 0 {
			t.Errorf("%s: %v, 브라우저 %d번", name, err, started)
		}
	}
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "b")
	write(t, criteriaPath, "바꾼 기준\n")
	if started, err := vu(t, "ollama", addr, "127.0.0.1:1"); err == nil || started > 0 {
		t.Errorf("커밋하지 않은 기준 변경: %v, 브라우저 %d번", err, started)
	}
	if _, err := os.Stat("out"); *calls > 0 || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("거부한 실행이 모델을 %d번 부르거나 결과를 남김: %v", *calls, err)
	}
}

func TestRunWritesRecords(t *testing.T) {
	addr, calls := setup(t)
	write(t, criteriaPath, "기준\n")
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "b")
	personas, err := virtualusers.Personas()
	if err != nil {
		t.Fatal(err)
	}
	if started, err := vu(t, "ollama", addr, "127.0.0.1:1"); err != nil || started != len(personas) || *calls != len(personas) {
		t.Fatalf("%v, 브라우저 %d번, 모델 %d번", err, started, *calls)
	}
	out := filepath.Join("out", "virtual-users", "r1")
	blob, err := exec.Command("git", "rev-parse", "HEAD:"+criteriaPath).Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range personas {
		var rec virtualusers.Record
		data, err := os.ReadFile(filepath.Join(out, p.ID+".json"))
		if err := errors.Join(err, json.Unmarshal(data, &rec)); err != nil {
			t.Fatal(err)
		}
		if rec.Outcome != virtualusers.GaveUp || rec.Criteria != strings.TrimSpace(string(blob)) || len(rec.BotVersion) != 40 || len(rec.Steps) != 1 {
			t.Errorf("%s: %+v", p.ID, rec)
		}
	}
	spans, err := os.ReadFile(filepath.Join(out, "spans.jsonl"))
	if err != nil || strings.Count(string(spans), `"bot.data_scope":"customer"`) != len(personas) {
		t.Errorf("span\n%s, %v", spans, err)
	}
	if started, err := vu(t, "ollama", addr, "127.0.0.1:1"); err == nil || started > 0 {
		t.Errorf("같은 실행 id를 다시 받음: %v", err)
	}
}
