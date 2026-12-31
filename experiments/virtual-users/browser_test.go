package virtualusers

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ai-workkit/ui-qa/demo"
)

// chromium은 url의 서버를 여는 실제 브라우저다. e2e/의 설치가 필요해 CI의 e2e job만 VU_BROWSER로 켠다.
func chromium(t *testing.T, url string) *Chromium {
	t.Helper()
	if os.Getenv("VU_BROWSER") != "1" {
		t.Skip("VU_BROWSER=1일 때만 실행")
	}
	// t.Context()는 Cleanup 전에 취소돼 프로세스를 먼저 끝낸다.
	b, err := StartChromium(context.WithoutCancel(t.Context()), "browser.ts", strings.TrimPrefix(url, "http://"), TestID("r1", "buyer"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}

func TestChromiumOnDemo(t *testing.T) {
	var log bytes.Buffer
	shop := httptest.NewServer(demo.New(&log))
	defer shop.Close()
	model := &fakeModel{answers: []string{
		`{"action":"back","reason":"첫 화면에서는 갈 곳이 없다"}`,
		click(0, "연필을 담는다"),
		click(3, "장바구니를 본다"),
		click(0, "주문하러 간다"),
		`{"action":"back","reason":"다시 본다"}`,
		click(0, "주문하러 간다"),
		`{"action":"fill","target":0,"text":"김가상","reason":"이름을 쓴다"}`,
		click(1, "주문한다"),
		`{"action":"done","reason":"주문 완료가 보인다"}`,
	}}
	rec, err := Run(t.Context(), buyer, model, chromium(t, shop.URL), Record{RunID: "r1"}, time.Now)
	if err != nil || rec.Outcome != ClaimedDone {
		t.Fatalf("%+v, %v", rec, err)
	}
	var paths []string
	for _, s := range rec.Steps {
		paths = append(paths, s.PathAfter)
	}
	if got, want := strings.Join(paths, " "), "/ / /cart /checkout /cart /checkout /checkout /checkout /checkout"; got != want {
		t.Errorf("화면 %s, 기대 %s", got, want)
	}
	if name := rec.Steps[1].Target.Name; name != "연필 담기" {
		t.Errorf("누른 요소 %q", name)
	}
	last := model.inputs[len(model.inputs)-1]
	if !strings.Contains(last, "주문 완료: order-1") || !strings.Contains(last, `"name":"받는 사람","filled":true`) {
		t.Errorf("마지막 화면 %s", last)
	}
	shop.Close() // 로그 쓰기가 끝나기를 기다린다
	if n := strings.Count(log.String(), `"test_id":"r1.buyer.0"`); n == 0 || n != strings.Count(log.String(), "\n") {
		t.Errorf("test_id가 없는 요청이 있음\n%s", log.String())
	}
}

func TestChromiumStaysOnDemo(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer other.Close()
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<img src="`+other.URL+`/pixel"><a href="/moved">이동</a><a href="`+other.URL+`">밖</a>
<script>fetch('`+other.URL+`/beacon', {mode: 'no-cors'}).catch(() => {})</script>`)
	}))
	defer shop.Close()
	for _, target := range []int{0, 1} {
		b := chromium(t, shop.URL)
		if s, err := b.Do(t.Context(), Command{Op: "open"}); err != nil || len(s.Elements) != 2 {
			t.Fatalf("%+v, %v", s, err)
		}
		if s, err := b.Do(t.Context(), Command{Op: "click", Target: target}); err == nil {
			t.Errorf("링크 %d: 데모 밖 화면 %+v", target, s)
		}
	}
	if n := leaked.Load(); n > 0 {
		t.Errorf("데모 밖 서버가 요청 %d개를 받음", n)
	}
}

func TestStartChromiumRejectsAddress(t *testing.T) {
	for _, addr := range []string{"example.com:80", "10.0.0.5:80", "localhost:80", "127.0.0.1"} {
		if _, err := StartChromium(t.Context(), "browser.ts", addr, "r.p.0"); err == nil {
			t.Errorf("%s: 받음", addr)
		}
	}
}
