package guard

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

const workflowPath = "../.github/workflows/assertguard.yml"

// workflow에는 assertguard.yml에 허용한 키만 있다. 다른 키는 해석 오류다.
// 그래서 job과 단계의 if, continue-on-error, 최상위 env와 defaults를 따로 찾지 않아도 된다.
type workflow struct {
	Name string `yaml:"name"`
	On   struct {
		PullRequest struct {
			Types []string `yaml:"types"`
		} `yaml:"pull_request"`
	} `yaml:"on"`
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Name           string            `yaml:"name"`
	RunsOn         string            `yaml:"runs-on"`
	TimeoutMinutes int               `yaml:"timeout-minutes"`
	Permissions    map[string]string `yaml:"permissions"`
	Steps          []workflowStep    `yaml:"steps"`
}

type workflowStep struct {
	Name string            `yaml:"name"`
	Uses string            `yaml:"uses"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
	Run  string            `yaml:"run"`
}

var pinnedAction = regexp.MustCompile(`^([a-z-]+/[a-z-]+)@[0-9a-f]{40}$`)

// actionInputs는 쓸 수 있는 액션과 그 입력 전부다.
var actionInputs = map[string]map[string]string{
	"actions/checkout": {
		"ref": "${{ github.event.pull_request.base.ref }}", "fetch-depth": "0", "persist-credentials": "false",
	},
	"actions/setup-go": {"go-version-file": "go.mod", "cache": "false"},
}

const gateStep = "단언 변경과 승인 확인"

func parseWorkflow(src string) (workflow, error) {
	var w workflow
	err := yaml.Load([]byte(src), &w, yaml.WithKnownFields())
	return w, err
}

func workflowProblems(src string) []string {
	w, err := parseWorkflow(src)
	if err != nil {
		return []string{"해석: " + err.Error()}
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if want := []string{"opened", "synchronize", "reopened", "labeled", "unlabeled"}; !slices.Equal(w.On.PullRequest.Types, want) {
		add("이벤트 %q", w.On.PullRequest.Types)
	}
	// 최상위 권한이 없으면 저장소의 기본 권한을 받는다. {}는 nil이 아니다.
	if w.Permissions == nil || len(w.Permissions) != 0 {
		add("최상위 권한 %v", w.Permissions)
	}
	job, ok := w.Jobs["assertguard"]
	if !ok || len(w.Jobs) != 1 {
		add("job은 assertguard 하나여야 함")
	}
	if job.Name != "단언 보호" {
		add("job 이름 %q", job.Name)
	}
	if !reflect.DeepEqual(job.Permissions, map[string]string{"contents": "read"}) {
		add("job 권한 %v", job.Permissions)
	}
	var used []string
	for _, s := range job.Steps {
		for key, value := range s.Env {
			if strings.Contains(strings.ToLower(value), "secrets") {
				add("비밀값 %s", key)
			}
			if token := value == "${{ github.token }}"; token != (key == "GITHUB_TOKEN" && s.Name == gateStep) {
				add("토큰 자리 %s의 %s", s.Name, key)
			}
			if !regexp.MustCompile(`^\$\{\{ github\.(token|event\.pull_request\.[a-z.]+) \}\}$`).MatchString(value) {
				add("env %s=%q", key, value)
			}
		}
		if strings.Contains(s.Run, "${{") {
			add("run의 표현식: %s", s.Name)
		}
		if s.Uses == "" {
			continue
		}
		m := pinnedAction.FindStringSubmatch(s.Uses)
		if m == nil || actionInputs[m[1]] == nil {
			add("액션 %q", s.Uses)
			continue
		}
		used = append(used, m[1])
		if !reflect.DeepEqual(s.With, actionInputs[m[1]]) {
			add("%s의 입력 %v", m[1], s.With)
		}
	}
	if !slices.Equal(used, []string{"actions/checkout", "actions/setup-go"}) {
		add("액션 순서 %q", used)
	}
	return problems
}

func readWorkflow(t *testing.T) string {
	t.Helper()
	src, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// 지금 파일에는 문제가 없고, 안전장치를 하나씩 빼면 그 문제가 나온다.
func TestWorkflow(t *testing.T) {
	src := readWorkflow(t)
	for _, p := range workflowProblems(src) {
		t.Errorf("%s: %s", workflowPath, p)
	}
	const (
		baseRef  = "          ref: ${{ github.event.pull_request.base.ref }}\n"
		jobPerm  = "    permissions:\n      contents: read\n"
		fetchEnv = "          PR_NUMBER: ${{ github.event.pull_request.number }}\n        run: git fetch"
	)
	for _, tc := range []struct{ name, old, new, want string }{
		{"base_checkout", baseRef, "", "actions/checkout의 입력"},
		{"head_checkout", baseRef, "          ref: ${{ github.event.pull_request.head.sha }}\n", "actions/checkout의 입력"},
		{"keeps_token", "persist-credentials: false", "persist-credentials: true", "actions/checkout의 입력"},
		{"build_cache", "          cache: false\n", "", "actions/setup-go의 입력"},
		{"unpinned", "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5", "actions/setup-go@v7", "액션 "},
		{"other_action", "actions/setup-go@", "actions/cache@", "액션 "},
		{"permissions", jobPerm, "    permissions:\n      contents: write\n", "job 권한"},
		{"extra_permission", jobPerm, jobPerm + "      pull-requests: write\n", "job 권한"},
		{"no_job_permissions", jobPerm, "", "job 권한"},
		{"top_permissions", "permissions: {}\n", "", "최상위 권한"},
		{"top_write_all", "permissions: {}\n", "permissions: write-all\n", "해석: "},
		{"no_job_condition", "    name: 단언 보호\n", "    name: 단언 보호\n    if: github.event.action != 'labeled'\n", "해석: "},
		{"no_step_condition", "      - name: " + gateStep + "\n", "      - name: " + gateStep + "\n        if: false\n", "해석: "},
		{"ignored_failure", "      - name: " + gateStep + "\n", "      - name: " + gateStep + "\n        continue-on-error: true\n", "해석: "},
		{"job_name", "    name: 단언 보호\n", "    name: assertguard\n", "job 이름"},
		{"second_job", "jobs:\n", "jobs:\n  other: {name: 단언 보호, runs-on: ubuntu-latest}\n", "job은 assertguard 하나"},
		{"pull_request_target", "  pull_request:\n", "  pull_request_target:\n", "해석: "},
		{"label_events", ", labeled, unlabeled]", "]", "이벤트"},
		{"token_elsewhere", fetchEnv, "          T: ${{ github.token }}\n" + fetchEnv, "토큰 자리"},
		{"secret", fetchEnv, "          T: ${{ secrets.X }}\n" + fetchEnv, "비밀값"},
		{"run_expression", `"refs/pull/$PR_NUMBER/head"`, `"refs/pull/${{ github.event.number }}/head"`, "run의 표현식"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if n := strings.Count(src, tc.old); n != 1 {
				t.Fatalf("워크플로에 %q가 %d개", tc.old, n)
			}
			got := workflowProblems(strings.Replace(src, tc.old, tc.new, 1))
			if !slices.ContainsFunc(got, func(p string) bool { return strings.HasPrefix(p, tc.want) }) {
				t.Errorf("문제 %q, 기대 %q", got, tc.want)
			}
		})
	}
}

// 워크플로에 적힌 명령을 base의 clone에서 그대로 실행한다. 단언을 지운 PR은 실패하고 아닌 PR은 통과한다.
func TestWorkflowSteps(t *testing.T) {
	w, err := parseWorkflow(readWorkflow(t))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
	} {
		t.Setenv(k, v)
	}
	command := func(dir string, env []string, name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(dir, name string, args ...string) string {
		t.Helper()
		out, err := command(dir, nil, name, args...)
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return out
	}

	// 원격에는 main과 PR head만 있다. PR 1은 seed의 단언을 지우고 PR 2는 문서만 바꾼다.
	seed, err := os.ReadFile("../e2e/tests/seed.spec.ts")
	if err != nil {
		t.Fatal(err)
	}
	assertion := regexp.MustCompile(`(?m)^ *await expect\(.*\n`)
	if !assertion.Match(seed) {
		t.Fatal("seed.spec.ts에 단언이 없음")
	}
	origin := t.TempDir()
	must(origin, "git", "init", "-q", "-b", "main")
	commit := func(name string, data []byte) string {
		t.Helper()
		file := filepath.Join(origin, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		must(origin, "git", "add", "-A")
		must(origin, "git", "commit", "-q", "-m", "c")
		return must(origin, "git", "rev-parse", "HEAD")
	}
	base := commit("e2e/tests/seed.spec.ts", seed)
	heads := map[string]string{}
	for number, change := range map[string]func() string{
		"1": func() string { return commit("e2e/tests/seed.spec.ts", assertion.ReplaceAll(seed, nil)) },
		"2": func() string { return commit("README.md", []byte("문서\n")) },
	} {
		must(origin, "git", "checkout", "-q", "--detach", base)
		heads[number] = change()
		must(origin, "git", "update-ref", "refs/pull/"+number+"/head", heads[number])
	}
	must(origin, "git", "checkout", "-q", "main")

	// 라벨이 없는 PR이다.
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		number := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if r.Header.Get("Authorization") != "Bearer x" || heads[number] == "" {
			http.NotFound(rw, r)
			return
		}
		_, _ = io.WriteString(rw, fmt.Sprintf(
			`{"user":{"login":"author"},"head":{"sha":%q,"ref":"x","repo":{"full_name":"o/r"}},"labels":[]}`, heads[number]))
	}))
	t.Cleanup(server.Close)

	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		number, summary string
		code            int
	}{{"1", "assertion_changed", 1}, {"2", "위반 없음", 0}} {
		t.Run("pr"+tc.number, func(t *testing.T) {
			temp := t.TempDir()
			clone := filepath.Join(temp, "clone")
			must(temp, "git", "clone", "-q", "--no-local", origin, clone)
			summary := filepath.Join(temp, "summary.md")
			env := []string{"RUNNER_TEMP=" + temp, "GITHUB_REPOSITORY=o/r", "GITHUB_API_URL=" + server.URL, "GITHUB_STEP_SUMMARY=" + summary,
				"GITHUB_TOKEN=x", "PR_NUMBER=" + tc.number, "BASE_SHA=" + base, "HEAD_SHA=" + heads[tc.number]}
			last := 0
			for _, s := range w.Jobs["assertguard"].Steps {
				if s.Run == "" {
					continue
				}
				dir := clone
				if strings.HasPrefix(s.Run, "go build") {
					dir = root // clone에는 화면 테스트만 있다
				}
				// Actions가 shell을 적지 않은 run에 쓰는 것과 같은 꼴이다.
				out, err := command(dir, env, "bash", "-e", "-c", s.Run)
				t.Logf("%s: %s", s.Name, out)
				if last = 0; err != nil {
					exit, ok := err.(*exec.ExitError)
					if !ok || s.Name != gateStep {
						t.Fatalf("%s: %v", s.Name, err)
					}
					last = exit.ExitCode()
				}
			}
			got, err := os.ReadFile(summary)
			if last != tc.code || err != nil || !strings.Contains(string(got), tc.summary) {
				t.Errorf("종료 코드 %d, 기대 %d, 요약 %s, %v", last, tc.code, got, err)
			}
			if _, err := os.Stat(filepath.Join(clone, "README.md")); !os.IsNotExist(err) {
				t.Error("PR의 파일이 작업 폴더에 풀림")
			}
		})
	}
}
