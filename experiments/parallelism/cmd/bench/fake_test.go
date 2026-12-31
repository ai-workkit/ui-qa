package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// nodeAhead는 가짜 노드의 시계가 이 컴퓨터보다 앞선 시간이다.
const nodeAhead = 3 * time.Second

// TestMain은 docker나 kind라는 이름으로 불리면 그 명령의 흉내를 낸다. 실제 docker와 kind는 부르지 않는다.
func TestMain(m *testing.M) {
	switch name := filepath.Base(os.Args[0]); name {
	case "docker", "kind":
		os.Exit(fakeCommand(os.Getenv("FAKE_DIR"), name, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// fakeCommand는 부른 명령을 calls에 적는다. 노드에 이미지가 있는지는 image 파일로 나타낸다.
func fakeCommand(dir, name string, args []string) int {
	line := strings.Join(append([]string{name}, args...), " ")
	fail := func(message any) int {
		fmt.Fprintln(os.Stderr, message)
		return 1
	}
	calls, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fail(err)
	}
	if _, err := fmt.Fprintln(calls, line); err != nil {
		return fail(err)
	}
	stored := filepath.Join(dir, "image")
	switch inNode := "docker exec " + node + " "; {
	case line == inNode+"date +%s%N":
		fmt.Println(time.Now().Add(nodeAhead).UnixNano())
	case line == inNode+"crictl pull "+image:
		err = os.WriteFile(stored, nil, 0o600)
	case line == inNode+"crictl rmi "+image:
		if os.Getenv("FAKE_IMAGE_STAYS") == "" {
			err = os.Remove(stored)
		}
	case line == inNode+"crictl inspecti -q "+image:
		_, err = os.Stat(stored)
	case line == "kind get kubeconfig --name "+cluster:
		var data []byte
		data, err = os.ReadFile(filepath.Join(dir, "kubeconfig"))
		fmt.Print(string(data))
	case strings.HasPrefix(line, "docker info "):
		fmt.Println(os.Getenv("FAKE_DOCKER_INFO"))
	case strings.HasPrefix(line, "kind create cluster "):
		var data []byte
		if data, err = io.ReadAll(os.Stdin); err == nil {
			err = os.WriteFile(filepath.Join(dir, "kind.yaml"), data, 0o600)
		}
		if err == nil {
			return fail("클러스터를 만들지 않음")
		}
	case os.Getenv("FAKE_DOWN_FAILS") != "":
		return fail("지우지 못함")
	}
	if errors.Is(err, os.ErrNotExist) {
		return fail("no such image")
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

// fakeCommands는 PATH를 가짜 docker와 kind만 있는 폴더로 바꾼다.
func fakeCommands(t *testing.T) (dir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	for _, name := range []string{"docker", "kind"} {
		if err := os.Symlink(self, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("FAKE_DIR", dir)
	// -race로 빌드한 실행 파일은 끝날 때 1초를 기다린다. 가짜 명령은 수백 번 불린다.
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	return dir
}

func calls(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// behavior는 배치 하나가 어디까지 가는지다. 빈 값은 끝까지 간다.
type behavior struct {
	stuck     string // "queue", "startup", "running"
	log       string // 멈춘 배치의 로그
	logStatus int
}

// fakeAPI는 Job, Pod 목록, 지켜보기, 로그만 아는 쿠버네티스 API다.
type fakeAPI struct {
	dir      string
	behave   func(index, attempt int) behavior
	dropping bool // 첫 Job이 만들어지면 지켜보기를 끊는다

	mu       sync.Mutex
	pods     map[string]string // Job 이름 → Pod JSON
	watchers map[chan string]bool
	active   int
	peak     map[string]int  // 실행 이름(b<시각>) → 동시에 있던 Job의 최댓값
	hadImage map[string]bool // 실행 이름 → 첫 Job을 만들 때 노드에 이미지가 있었는지
	bad      []string        // 받으면 안 되는 요청
}

func startAPI(t *testing.T, dir string, f *fakeAPI) *fakeAPI {
	t.Helper()
	f.dir, f.watchers = dir, map[chan string]bool{}
	f.peak, f.hadImage = map[string]int{}, map[string]bool{}
	if f.pods == nil {
		f.pods = map[string]string{}
	}
	server := httptest.NewUnstartedServer(f)
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	server.StartTLS()
	t.Cleanup(server.Close)
	t.Cleanup(server.CloseClientConnections)

	pair := server.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(kind string, der []byte) string {
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
	}
	cert := encode("CERTIFICATE", pair.Certificate[0])
	config := fmt.Sprintf("clusters:\n- cluster: {server: %q, certificate-authority-data: %s}\n"+
		"users:\n- user: {client-certificate-data: %s, client-key-data: %s}\n",
		server.URL, cert, cert, encode("PRIVATE KEY", key))
	if err := os.WriteFile(filepath.Join(dir, "kubeconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func podJSON(job, status string) string {
	return fmt.Sprintf(`{"metadata":{"name":"%s-pod","labels":{"%s":"%s"}},"status":%s}`, job, jobLabel, job, status)
}

const scheduledStatus = `"conditions":[{"type":"PodScheduled","status":"True"}]`

// set은 아직 지우지 않은 Pod의 상태를 바꾸고 지켜보는 쪽에 알린다. 잠근 채로 부른다.
func (f *fakeAPI) set(job, status string) {
	if _, ok := f.pods[job]; !ok {
		return
	}
	f.pods[job] = podJSON(job, status)
	for w := range f.watchers {
		w <- `{"type":"MODIFIED","object":` + f.pods[job] + "}\n"
	}
}

// batch는 만들어진 Job 하나를 정해진 곳까지 진행시킨다.
func (f *fakeAPI) batch(job string, b behavior) {
	step := func(status string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.set(job, status)
	}
	if b.stuck == "queue" {
		return
	}
	step(`{"phase":"Pending",` + scheduledStatus + `}`)
	if b.stuck != "" {
		return
	}
	now := func() int64 { return time.Now().Add(nodeAhead).UnixNano() }
	var s stamp
	time.Sleep(20 * time.Millisecond)
	s.Start = now()
	time.Sleep(40 * time.Millisecond)
	s.Ready = now()
	time.Sleep(40 * time.Millisecond)
	s.End = now()
	data, err := json.Marshal(s)
	if err != nil {
		panic(err) // 정수만 담음
	}
	step(fmt.Sprintf(`{"phase":"Succeeded",%s,"containerStatuses":[{"state":{"terminated":{"reason":"Completed","message":%q}}}]}`,
		scheduledStatus, data))
}

// stamp는 cmd/batch가 남기는 줄과 같은 모양이다.
type stamp struct {
	Start int64 `json:"start"`
	Ready int64 `json:"ready,omitempty"`
	End   int64 `json:"end,omitempty"`
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch path := r.URL.Path; {
	case r.Method == "GET" && path == podsPath && r.URL.Query().Get("watch") == "1":
		f.watch(w, r)
	case r.Method == "GET" && path == podsPath:
		f.mu.Lock()
		defer f.mu.Unlock()
		items := []json.RawMessage{}
		for _, p := range f.pods {
			items = append(items, json.RawMessage(p))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	case r.Method == "GET" && strings.HasSuffix(path, "/log"):
		index, attempt := split(strings.TrimSuffix(strings.TrimPrefix(path, podsPath+"/"), "-pod/log"))
		b := f.behave(index, attempt)
		if b.logStatus != 0 {
			w.WriteHeader(b.logStatus)
		}
		_, _ = io.WriteString(w, b.log)
	case r.Method == "POST" && path == jobsPath:
		f.create(w, r)
	case r.Method == "DELETE" && path == jobsPath:
		f.mu.Lock()
		defer f.mu.Unlock()
		clear(f.pods)
	case r.Method == "DELETE" && strings.HasPrefix(path, jobsPath+"/"):
		f.mu.Lock()
		defer f.mu.Unlock()
		job := strings.TrimPrefix(path, jobsPath+"/")
		if _, ok := f.pods[job]; ok {
			delete(f.pods, job)
			f.active--
		}
	default:
		f.mu.Lock()
		defer f.mu.Unlock()
		f.bad = append(f.bad, r.Method+" "+r.URL.String())
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAPI) create(w http.ResponseWriter, r *http.Request) {
	var job struct{ Metadata struct{ Name string } }
	if err := json.NewDecoder(r.Body).Decode(&job); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	name := job.Metadata.Name
	index, attempt := split(name)
	run, _, _ := strings.Cut(name, "-")
	_, err := os.Stat(filepath.Join(f.dir, "image"))

	f.mu.Lock()
	defer f.mu.Unlock()
	if _, seen := f.hadImage[run]; !seen {
		f.hadImage[run] = err == nil
	}
	f.active++
	f.peak[run] = max(f.peak[run], f.active)
	f.pods[name] = ""
	f.set(name, `{"phase":"Pending"}`)
	w.WriteHeader(http.StatusCreated)
	if f.dropping {
		for c := range f.watchers {
			close(c)
			delete(f.watchers, c)
		}
	}
	go f.batch(name, f.behave(index, attempt))
}

func (f *fakeAPI) watch(w http.ResponseWriter, r *http.Request) {
	events := make(chan string, 1000)
	f.mu.Lock()
	f.watchers[events] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.watchers, events)
	}()
	flush := http.NewResponseController(w).Flush
	if flush() != nil {
		return
	}
	for {
		select {
		case e, ok := <-events:
			if !ok {
				return
			}
			if _, err := io.WriteString(w, e); err != nil || flush() != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// split은 b<시각>-<테스트>-<시도>에서 테스트와 시도를 읽는다.
func split(job string) (index, attempt int) {
	parts := strings.Split(job, "-")
	if len(parts) != 3 {
		panic("Job 이름을 읽지 못함: " + job)
	}
	index, indexErr := strconv.Atoi(parts[1])
	attempt, attemptErr := strconv.Atoi(parts[2])
	if err := errors.Join(indexErr, attemptErr); err != nil {
		panic(err)
	}
	return index, attempt
}
