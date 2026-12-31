package demo

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const clickBody = `{"at":1767323045123,"type":"click","path":"/","target":{"role":"button","name":"연필 담기"}}`

func TestCollect(t *testing.T) {
	const at = `"at":"2026-01-02T03:04:05.123Z","session":"run.a.0"`
	for name, c := range map[string]struct {
		session, method, body string
		status                int
		want                  string // 클릭 기록 전체. 비면 남기지 않음
	}{
		"click":     {"run.a.0", "POST", clickBody, 204, `{` + at + `,"type":"click","path":"/","target":{"role":"button","name":"연필 담기"}}`},
		"view":      {"run.a.0", "POST", `{"at":1767323045123,"type":"view","path":"/cart"}`, 204, `{` + at + `,"type":"view","path":"/cart"}`},
		"not_known": {"run.a.0", "POST", strings.Replace(clickBody, "연필 담기", "typed-secret", 1), 204, `{` + at + `,"type":"click","path":"/","target":{"role":"button","name":"[가림]"}}`},
		// 이름은 같아도 종류나 화면이 다르면 모르는 자리다.
		"other_role": {"run.a.0", "POST", strings.Replace(clickBody, "button", "other", 1), 204, `{` + at + `,"type":"click","path":"/","target":{"role":"other","name":"[가림]"}}`},
		"other_page": {"run.a.0", "POST", strings.Replace(clickBody, `"/"`, `"/cart"`, 1), 204, `{` + at + `,"type":"click","path":"/cart","target":{"role":"button","name":"[가림]"}}`},
		// 정한 항목 밖의 값은 버린다.
		"extra":          {"run.a.0", "POST", strings.Replace(clickBody, `{"at"`, `{"value":"typed-secret","at"`, 1), 204, `{` + at + `,"type":"click","path":"/","target":{"role":"button","name":"연필 담기"}}`},
		"value_in_path":  {"run.a.0", "POST", strings.Replace(clickBody, `"/"`, `"/checkout?r=typed-secret"`, 1), 422, ""},
		"value_in_role":  {"run.a.0", "POST", strings.Replace(clickBody, "button", "typed-secret", 1), 422, ""},
		"value_in_type":  {"run.a.0", "POST", strings.Replace(clickBody, "click", "typed-secret", 1), 422, ""},
		"no_target":      {"run.a.0", "POST", `{"at":1767323045123,"type":"click","path":"/"}`, 422, ""},
		"view_target":    {"run.a.0", "POST", strings.Replace(clickBody, "click", "view", 1), 422, ""},
		"no_time":        {"run.a.0", "POST", `{"type":"view","path":"/"}`, 422, ""},
		"far_time":       {"run.a.0", "POST", `{"at":999999999999999,"type":"view","path":"/"}`, 422, ""},
		"no_session":     {"", "POST", clickBody, 422, ""},
		"bad_session":    {"typed secret", "POST", clickBody, 422, ""},
		"broken":         {"run.a.0", "POST", `{"at":`, 400, ""},
		"over_4KiB":      {"run.a.0", "POST", clickBody + strings.Repeat(" ", maxBody), 400, ""},
		"another_method": {"run.a.0", "GET", "", 405, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var log, clicks bytes.Buffer
			rec := do(NewCollecting(&log, &clicks), c.session, c.method, "/collect?token=typed-secret", c.body)
			if rec.Code != c.status {
				t.Errorf("status = %d, want %d", rec.Code, c.status)
			}
			if got := strings.TrimSuffix(clicks.String(), "\n"); got != c.want {
				t.Errorf("기록 = %s\nwant %s", got, c.want)
			}
			if out := rec.Body.String() + clicks.String(); strings.Contains(out, "secret") {
				t.Errorf("입력값이 남음: %s", out)
			}
			// 판정(judge)은 서버 로그의 POST를 제품의 쓰기로 센다.
			if log.Len() > 0 {
				t.Errorf("수집 요청이 서버 로그에 남음: %s", &log)
			}
		})
	}
}

func TestCollectWriteFailureReturns500(t *testing.T) {
	h := NewCollecting(io.Discard, writerFunc(func([]byte) (int, error) { return 0, errors.New("disk full") }))
	if rec := do(h, "run.a.0", "POST", "/collect", clickBody); rec.Code != 500 {
		t.Errorf("status = %d", rec.Code)
	}
}

// -race로 돌려야 기록 쓰기의 동시 접근을 잡는다.
func TestConcurrentCollectWritesWholeLines(t *testing.T) {
	var clicks bytes.Buffer
	h := NewCollecting(io.Discard, &clicks)
	const n = 50
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { do(h, "run.a.0", "POST", "/collect", clickBody) })
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSuffix(clicks.String(), "\n"), "\n")
	for _, line := range lines {
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil || !e.At.Equal(time.UnixMilli(1767323045123)) {
			t.Fatalf("%q: %v", line, err)
		}
	}
	if len(lines) != n {
		t.Errorf("%d줄, want %d", len(lines), n)
	}
}

// 수집을 켜지 않은 데모는 화면과 요청 목록이 그대로다. 켜면 화면에 스크립트 하나만 더한다.
func TestCollectorIsOptIn(t *testing.T) {
	pages, err := Pages()
	if err != nil {
		t.Fatal(err)
	}
	if code := do(New(io.Discard), "run.a.0", "POST", "/collect", clickBody).Code; code != http.StatusNotFound {
		t.Errorf("수집을 켜지 않았는데 status = %d", code)
	}
	h := NewCollecting(io.Discard, io.Discard)
	for path, page := range pages {
		got := do(h, "", "GET", path, "").Body.String()
		if rest := strings.Replace(got, "<script>\n"+collector+"</script>\n", "", 1); rest != string(page) || got == rest {
			t.Errorf("%s: 스크립트 말고 다른 것이 바뀌거나 스크립트가 없음\n%s", path, got)
		}
	}
}

// 화면에 있는 이름이 목록에 없으면 가려져 다른 자리와 섞인다.
func TestEveryElementOnPagesIsKnown(t *testing.T) {
	pages, err := Pages()
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{"a": "link", "button": "button", "label": "textbox"}
	found := 0
	for path, page := range pages {
		for _, m := range regexp.MustCompile(`<(a|button|label)[ >][^<]*`).FindAllStringSubmatch(string(page), -1) {
			_, name, _ := strings.Cut(m[0], ">")
			found++
			if target := (Target{roles[m[1]], strings.TrimSpace(name)}); !known(path, target) {
				t.Errorf("%s: 목록에 없음 %+v", path, target)
			}
		}
	}
	if found != 6 {
		t.Errorf("찾은 요소 %d개", found)
	}
}
