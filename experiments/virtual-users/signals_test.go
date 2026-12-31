package virtualusers

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ai-workkit/ui-qa/demo"
	"github.com/ai-workkit/ui-qa/serverlog"
)

var pencil = demo.Target{Role: "button", Name: "연필 담기"}

// clicksAt은 한 세션이 같은 자리를 누른 이벤트다. 시각은 첫 클릭부터의 ms다.
func clicksAt(target demo.Target, ms ...int) []demo.Event {
	var out []demo.Event
	for _, d := range ms {
		at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC).Add(time.Duration(d) * time.Millisecond)
		out = append(out, demo.Event{At: at, Session: "s.a.0", Type: demo.EventClick, Path: "/", Target: &target})
	}
	return out
}

func logOf(session string, events ...string) []serverlog.Record {
	paths := map[string]string{"page.viewed": "/", "order.submitted": "/api/orders", "order.rejected": "/api/orders"}
	var out []serverlog.Record
	for _, e := range events {
		out = append(out, serverlog.Record{Entry: serverlog.Entry{TestID: session, Path: paths[e], Event: e}})
	}
	return out
}

func TestRageClick(t *testing.T) {
	notebook := demo.Target{Role: "button", Name: "공책 담기"}
	for name, c := range map[string]struct {
		events []demo.Event
		want   bool
	}{
		"three":         {clicksAt(pencil, 0, 10, 20), false},
		"four":          {clicksAt(pencil, 0, 300, 600, 900), true},
		"exactly_1s":    {clicksAt(pencil, 0, 300, 600, 1000), true},
		"over_1s":       {clicksAt(pencil, 0, 300, 600, 1001), false},
		"five_over_1s":  {clicksAt(pencil, 0, 300, 600, 1001, 1002), true},
		"three_per_sec": {clicksAt(pencil, 0, 400, 800, 1200, 1600, 2000), false},
		"late_burst":    {clicksAt(pencil, 0, 5000, 5100, 5200, 5300), true},
		"unordered":     {clicksAt(pencil, 900, 0, 600, 300), true}, // 요청이 뒤바뀌어 도착함
		"two_places":    {append(clicksAt(pencil, 0, 200, 400), clicksAt(notebook, 100, 300, 500)...), false},
	} {
		s, err := ActualSignals(c.events, logOf("s.a.0", "page.viewed"))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := s.Places[Place{RepeatClick, "/", Target(pencil)}] == 1; got != c.want {
			t.Errorf("%s: rage click %v, want %v", name, got, c.want)
		}
	}
	// 다른 세션의 클릭은 합치지 않는다.
	events := clicksAt(pencil, 0, 100, 200, 300)
	events[3].Session = "s.b.0"
	s, err := ActualSignals(events, append(logOf("s.a.0", "page.viewed"), logOf("s.b.0", "page.viewed")...))
	if err != nil || s.Places[Place{RepeatClick, "/", Target(pencil)}] != 0 {
		t.Errorf("두 세션의 클릭을 합침: %v, %v", s, err)
	}
}

func TestExit(t *testing.T) {
	at := func(s int, path string) demo.Event {
		return demo.Event{At: time.Unix(int64(s), 0), Session: "s.a.0", Type: demo.EventView, Path: path}
	}
	for name, c := range map[string]struct {
		events []demo.Event
		log    []string
		want   string // 이탈한 화면. 비면 이탈이 아님
	}{
		"last_page": {[]demo.Event{at(1, "/"), at(2, "/cart")}, []string{"page.viewed"}, "/cart"},
		// 뒤로 가기로 되살린 화면은 서버 로그에 없고 이벤트에만 있다.
		"back":      {[]demo.Event{at(1, "/"), at(2, "/cart"), at(3, "/")}, []string{"page.viewed"}, "/"},
		"unordered": {[]demo.Event{at(2, "/cart"), at(1, "/")}, []string{"page.viewed"}, "/cart"},
		"rejected":  {[]demo.Event{at(1, "/checkout")}, []string{"page.viewed", "order.rejected"}, "/checkout"},
		"ordered":   {[]demo.Event{at(1, "/checkout"), at(2, "/")}, []string{"page.viewed", "order.submitted"}, ""},
	} {
		s, err := ActualSignals(c.events, logOf("s.a.0", c.log...))
		if err != nil {
			t.Fatal(name, err)
		}
		want := map[Place]int{}
		if c.want != "" {
			want[Place{Kind: Exit, Path: c.want}] = 1
		}
		if !maps.Equal(s.Places, want) {
			t.Errorf("%s: %v, want %v", name, s.Places, want)
		}
	}
}

func TestActualSignalsRejectsMismatch(t *testing.T) {
	events := clicksAt(pencil, 0)
	virtual := clicksAt(pencil, 0)
	virtual[0].Session = "r9.first-visit.0"
	for name, c := range map[string]struct {
		events []demo.Event
		log    []serverlog.Record
	}{
		"none":        {nil, nil},
		"other_log":   {events, logOf("s.b.0", "page.viewed")},
		"lost_events": {events, append(logOf("s.a.0", "page.viewed"), logOf("s.b.0", "page.viewed")...)},
		"virtual":     {virtual, logOf("r9.first-visit.0", "page.viewed")},
	} {
		if s, err := ActualSignals(c.events, c.log); err == nil {
			t.Errorf("%s: 받음 %+v", name, s)
		}
	}
	// 헤더 없이 온 요청(상태 확인)은 세션이 아니다.
	if _, err := ActualSignals(events, append(logOf("", "health.checked", "page.viewed"), logOf("s.a.0", "page.viewed")...)); err != nil {
		t.Error(err)
	}
}

func TestReadEventsRejects(t *testing.T) {
	const good = `{"at":"2026-01-02T03:04:05Z","session":"s.a.0","type":"view","path":"/"}` + "\n"
	for name, text := range map[string]string{
		"truncated":   good + strings.TrimSuffix(good, "\n"),
		"not_json":    "x\n",
		"extra":       strings.Replace(good, `{`, `{"value":"a",`, 1),
		"no_time":     strings.Replace(good, `"at":"2026-01-02T03:04:05Z",`, "", 1),
		"no_session":  strings.Replace(good, `"s.a.0"`, `""`, 1),
		"no_target":   strings.Replace(good, "view", "click", 1),
		"other_type":  strings.Replace(good, "view", "key", 1),
		"two_in_line": strings.TrimSuffix(good, "\n") + good,
	} {
		path := filepath.Join(t.TempDir(), "clicks.jsonl")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if events, err := ReadEvents(path); err == nil {
			t.Errorf("%s: 받음 %+v", name, events)
		}
	}
}

// fixtures는 testdata의 합성 세션 넷과 가상 고객 셋이다.
func fixtures(t *testing.T) (virtual, actual Signals) {
	t.Helper()
	events, err := ReadEvents("testdata/clicks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	log, err := serverlog.Read("testdata/server.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if actual, err = ActualSignals(events, log); err != nil {
		t.Fatal(err)
	}
	virtualLog, err := serverlog.Read("testdata/virtual-server.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if virtual, err = VirtualSignals(records(t), virtualLog); err != nil {
		t.Fatal(err)
	}
	return virtual, actual
}

func records(t *testing.T) []Record {
	t.Helper()
	recs, err := ReadRecords("testdata/virtual", "r1")
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func TestSignalsOnFixtures(t *testing.T) {
	virtual, actual := fixtures(t)
	button := func(path, name string) Place { return Place{RepeatClick, path, Target{"button", name}} }
	exit := func(path string) Place { return Place{Kind: Exit, Path: path} }
	// slow 세션(1.001초에 4번)과 order 세션(3번)은 rage click이 아니다.
	want := Signals{Sessions: 4, Reached: []int{3, 3, 2, 1}, Places: map[Place]int{
		button("/", "연필 담기"): 1, button("/checkout", "주문 제출"): 1, exit("/cart"): 1, exit("/checkout"): 1, exit("/"): 1,
	}}
	if actual.Sessions != want.Sessions || !slices.Equal(actual.Reached, want.Reached) || !maps.Equal(actual.Places, want.Places) {
		t.Errorf("실제 %+v\nwant %+v", actual, want)
	}
	// price-checker가 연필 담기를 잇달아 3번 누른 것은 헤맨 자리가 아니다.
	want = Signals{Sessions: 3, Reached: []int{3, 3, 1, 1}, Places: map[Place]int{
		button("/", "연필 담기"): 1, button("/", "지우개 담기"): 1, exit("/cart"): 1, exit("/"): 1,
	}}
	if virtual.Sessions != want.Sessions || !slices.Equal(virtual.Reached, want.Reached) || !maps.Equal(virtual.Places, want.Places) {
		t.Errorf("가상 %+v\nwant %+v", virtual, want)
	}
}

// 끝까지 가지 못한 실행의 마지막 화면은 이탈이 아니다.
func TestVirtualSignalsSkipsInterrupted(t *testing.T) {
	log, err := serverlog.Read("testdata/virtual-server.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	recs := records(t)
	recs[1].Outcome = ModelError
	s, err := VirtualSignals(recs, log)
	if err != nil || s.Sessions != 2 || s.Places[Place{Kind: Exit, Path: "/cart"}] != 0 {
		t.Errorf("%+v, %v", s, err)
	}
	if s, err := VirtualSignals(records(t), logOf("r2.first-visit.0", "page.viewed")); err == nil {
		t.Errorf("다른 실행의 로그를 받음: %+v", s)
	}
}

func TestReadRecordsRejects(t *testing.T) {
	good := records(t)[0]
	for name, change := range map[string]func(*Record){
		"version":  func(r *Record) { r.Version = 2 },
		"run":      func(r *Record) { r.RunID = "r2" },
		"test_id":  func(r *Record) { r.TestID = "r1.other.0" },
		"no_steps": func(r *Record) { r.Steps = nil },
	} {
		dir := t.TempDir()
		rec := good
		change(&rec)
		data, err := json.Marshal(rec)
		if err := errors.Join(err, os.WriteFile(filepath.Join(dir, "a.json"), data, 0o600)); err != nil {
			t.Fatal(err)
		}
		if recs, err := ReadRecords(dir, "r1"); err == nil {
			t.Errorf("%s: 받음 %+v", name, recs)
		}
	}
	if _, err := ReadRecords(t.TempDir(), "r1"); err == nil {
		t.Error("기록이 없는 폴더를 받음")
	}
}
