package demo

import (
	_ "embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"
)

const (
	// EventView는 화면을 연 것, EventClick은 마우스나 손가락으로 누른 것이다.
	EventView  = "view"
	EventClick = "click"

	collectPath = "/collect"
	maskedName  = "[가림]"
)

//go:embed static/collect.js
var collector string

// Target은 누른 요소다. Name은 상점이 정한 이름만 담고 나머지는 가린다.
type Target struct {
	Role string `json:"role"` // link, button, textbox, select, other
	Name string `json:"name"`
}

// Event는 클릭 기록 한 줄이다. 입력한 값을 담는 항목은 없다.
type Event struct {
	At      time.Time `json:"at"`      // 브라우저의 시각(ms)
	Session string    `json:"session"` // x-test-id. 서버 로그의 test_id와 같다
	Type    string    `json:"type"`
	Path    string    `json:"path"`
	Target  *Target   `json:"target,omitempty"` // click에만 있음
}

var (
	roles          = []string{"link", "button", "textbox", "select", "other"}
	sessionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,127}$`)
	// fixedTargets는 화면의 HTML에 적힌 요소다. 상품의 담기 버튼은 items에서 만든다.
	fixedTargets = map[string][]Target{
		"/":         {{"link", "장바구니"}},
		"/cart":     {{"link", "주문하기"}, {"link", "상품 목록"}},
		"/checkout": {{"textbox", "받는 사람"}, {"button", "주문 제출"}, {"link", "상품 목록"}},
	}
)

// known은 path 화면에 상점이 둔 요소인지 본다. 입력한 글이 이름에 섞이면 여기에 걸리지 않는다.
func known(path string, t Target) bool {
	return slices.Contains(fixedTargets[path], t) ||
		path == "/" && t.Role == "button" && slices.ContainsFunc(items, func(it item) bool { return t.Name == it.Name+" 담기" })
}

// NewCollecting은 New에 클릭 수집을 더한 처리기다. 화면마다 스크립트를 넣고 이벤트마다 clicks에 JSON 한 줄을 쓴다.
// x-test-id가 있는 합성 세션만 받는다. 수집 요청은 판정에 쓰는 log에 남기지 않는다.
func NewCollecting(serverLog, clicks io.Writer) http.Handler {
	shop := newShop(serverLog, "<script>\n"+collector+"</script>\n")
	var mu sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != collectPath {
			shop.ServeHTTP(w, r)
			return
		}
		line, status := readEvent(r)
		if status == http.StatusNoContent {
			mu.Lock()
			_, err := clicks.Write(line)
			mu.Unlock()
			if err != nil {
				log.Printf("demo: 클릭 기록 쓰기 실패: %v", err)
				status = http.StatusInternalServerError
			}
		}
		w.WriteHeader(status)
	})
}

// readEvent는 정한 항목만 골라 기록 한 줄을 만든다. 상태가 204가 아니면 남길 것이 없다.
func readEvent(r *http.Request) ([]byte, int) {
	if r.Method != http.MethodPost {
		return nil, http.StatusMethodNotAllowed
	}
	var req struct {
		At     int64   `json:"at"` // epoch ms
		Type   string  `json:"type"`
		Path   string  `json:"path"`
		Target *Target `json:"target"`
	}
	if err := decode(r, &req); err != nil {
		return nil, http.StatusBadRequest
	}
	session := r.Header.Get(testIDHeader)
	_, page := pageFiles[req.Path]
	if !sessionPattern.MatchString(session) || !page || req.At <= 0 ||
		req.Type != EventView && req.Type != EventClick || (req.Type == EventClick) != (req.Target != nil) ||
		req.Target != nil && !slices.Contains(roles, req.Target.Role) {
		return nil, http.StatusUnprocessableEntity
	}
	if req.Target != nil && !known(req.Path, *req.Target) {
		req.Target.Name = maskedName
	}
	line, err := json.Marshal(Event{time.UnixMilli(req.At).UTC(), session, req.Type, req.Path, req.Target})
	if err != nil { // 시각이 RFC 3339의 범위 밖
		return nil, http.StatusUnprocessableEntity
	}
	return append(line, '\n'), http.StatusNoContent
}
