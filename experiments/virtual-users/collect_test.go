package virtualusers

import (
	"bytes"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ai-workkit/ui-qa/demo"
	"github.com/ai-workkit/ui-qa/runner"
	"github.com/ai-workkit/ui-qa/serverlog"
)

// 실제 브라우저의 클릭이 가려져 모이고, 모은 파일로 신호가 계산되는지 본다.
func TestChromiumCollectsClicks(t *testing.T) {
	if os.Getenv("VU_BROWSER") != "1" {
		t.Skip("VU_BROWSER=1일 때만 실행")
	}
	const typed = "김가상"
	var log, clicks bytes.Buffer
	shop := httptest.NewServer(demo.NewCollecting(&log, &clicks))
	defer shop.Close()
	out, err := runner.Command(t.Context(), "node", "testdata/sessions.ts", strings.TrimPrefix(shop.URL, "http://"), typed).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	shop.Close() // 기록 쓰기가 끝나기를 기다린다
	if strings.Contains(clicks.String()+log.String(), typed) {
		t.Errorf("입력한 값이 기록에 남음\n%s%s", &clicks, &log)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"clicks.jsonl": clicks.Bytes(), "server.jsonl": log.Bytes()} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	events, err := ReadEvents(filepath.Join(dir, "clicks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	// 상점의 요소는 이름이 남고, 요소가 아닌 제목은 가려진다. Enter가 만든 클릭은 세지 않는다.
	got := map[string]int{}
	for _, e := range events {
		if e.Type == demo.EventClick {
			got[fmt.Sprintf("%s %s %s %s", e.Session, e.Path, e.Target.Role, e.Target.Name)]++
		}
	}
	want := map[string]int{
		"s1.rage.0 / button 연필 담기":           4,
		"s1.rage.0 / other [가림]":             1,
		"s1.rage.0 / link 장바구니":              1,
		"s1.order.0 / button 연필 담기":          1,
		"s1.order.0 / button 공책 담기":          1,
		"s1.order.0 / button 지우개 담기":         1,
		"s1.order.0 / link 장바구니":             2,
		"s1.order.0 /cart link 상품 목록":        1,
		"s1.order.0 /cart link 주문하기":         1,
		"s1.order.0 /checkout textbox 받는 사람": 2,
		"s1.order.0 /checkout button 주문 제출":  1,
		"s1.order.0 /checkout link 상품 목록":    1,
	}
	if !maps.Equal(got, want) {
		t.Errorf("클릭 %v\nwant %v", got, want)
	}
	entries, err := serverlog.Read(filepath.Join(dir, "server.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := ActualSignals(events, entries)
	if err != nil {
		t.Fatal(err)
	}
	places := map[Place]int{{RepeatClick, "/", Target(pencil)}: 1, {Kind: Exit, Path: "/"}: 1}
	if s.Sessions != 2 || !maps.Equal(s.Places, places) || !slices.Equal(s.Reached, []int{2, 2, 1, 1}) {
		t.Errorf("신호 %+v", s)
	}
}
