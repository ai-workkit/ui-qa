package issuedraft

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	trace1 = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	trace2 = "00-1af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	secret = "propose-token-for-test"
)

// proposalAPI는 온톨로지의 POST /v1/proposals를 흉내 낸다. 규칙은 ontology의 docs/design/proposals.md와 api/openapi.yaml.
// 실제로 이슈를 만들거나 바깥에 보내지 않는다.
type proposalAPI struct {
	proposers []string // create_issue를 제안할 수 있는 봇
	bot       string   // secret 토큰의 봇
	failAfter int      // 앞의 몇 번은 제안을 기록한 뒤 503으로 답함

	requests int
	recorded map[string]string // 제안 id → dedupe_key
}

func (f *proposalAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests++
	reply := func(status int, body map[string]any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	data, err := io.ReadAll(r.Body)
	if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/proposals" {
		reply(http.StatusNotFound, nil)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+secret {
		reply(http.StatusUnauthorized, map[string]any{"code": "unauthorized"})
		return
	}
	var ask struct {
		Action       string            `json:"action"`
		Params       map[string]string `json:"params"`
		Reason       string            `json:"reason"`
		EvidenceRefs []string          `json:"evidence_refs"`
		Attachments  []struct {
			Name    string `json:"name"`
			Content []byte `json:"content"`
		} `json:"attachments"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&ask) != nil || ask.Action != "create_issue" || ask.Reason == "" || len(ask.Attachments) != 1 ||
		ask.Attachments[0].Name != ask.Params["body"] || !slices.Equal(ask.EvidenceRefs, []string{ask.Params["evidence"]}) {
		reply(http.StatusBadRequest, map[string]any{"code": "bad_request", "reason": ask.Params["title"]})
		return
	}
	if !slices.Contains(f.proposers, f.bot) {
		reply(http.StatusForbidden, map[string]any{"code": "not_proposer"})
		return
	}
	sum := sha256.Sum256([]byte(f.bot + r.Header.Get("traceparent")[3:35] + string(data)))
	id := "p-" + hex.EncodeToString(sum[:16])
	if _, known := f.recorded[id]; !known {
		for _, key := range f.recorded {
			if key == ask.Params["dedupe_key"] {
				reply(http.StatusUnprocessableEntity, map[string]any{"code": "proposal_refused", "proposal_id": id,
					"refusal": "validation:no_open_duplicate", "reason": "같은 dedupe_key의 열린 이슈나 대기 제안이 있음"})
				return
			}
		}
		if f.recorded == nil {
			f.recorded = map[string]string{}
		}
		f.recorded[id] = ask.Params["dedupe_key"]
	}
	if f.requests <= f.failAfter {
		reply(http.StatusServiceUnavailable, map[string]any{"code": "proposal_unavailable"})
		return
	}
	reply(http.StatusOK, map[string]any{"proposal_id": id, "status": "pending", "expires_at": 1893456000, "message": map[string]any{}})
}

func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	return server.URL
}

func proposer(t *testing.T, url, trace string) *Proposer {
	t.Helper()
	p, err := NewProposer(url, secret, trace)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// failedDraft는 testdata/failed의 초안이다.
func failedDraft(t *testing.T) Draft {
	t.Helper()
	var d Draft
	data, err := os.ReadFile(filepath.Join("testdata", "failed", "issue.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	if d.Content, err = os.ReadFile(filepath.Join("testdata", "failed", bodyName)); err != nil {
		t.Fatal(err)
	}
	return d
}

// 응답을 받지 못해 다시 보내도 제안은 하나다. 다른 실행이 같은 실패를 내면 서버가 거부한다.
func TestProposeOnce(t *testing.T) {
	api := &proposalAPI{proposers: []string{"ui-qa"}, bot: "ui-qa", failAfter: 1}
	url, d := serve(t, api), failedDraft(t)
	p := proposer(t, url, trace1)
	if id, err := Submit(t.Context(), p, d); !errors.Is(err, ErrUnavailable) || id != "" {
		t.Fatalf("%q %v", id, err)
	}
	first, err := Submit(t.Context(), p, d)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Submit(t.Context(), proposer(t, url, trace1), d)
	if err != nil || again != first {
		t.Errorf("다시 보낸 제안 %q, 처음 %q, %v", again, first, err)
	}
	if _, err := Submit(t.Context(), proposer(t, url, trace2), d); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "validation:no_open_duplicate") {
		t.Errorf("다른 실행: %v", err)
	}
	if len(api.recorded) != 1 || api.recorded[first] != d.Params.DedupeKey {
		t.Errorf("기록된 제안 %v, 기대 %q 하나", api.recorded, first)
	}
}

func TestProposeNotAllowed(t *testing.T) {
	d := failedDraft(t)
	// ontology의 지금 정의(testdata/create_issue.yaml)는 ui-qa의 제안을 받지 않는다.
	api := &proposalAPI{proposers: []string{"ops-board", "work-bot"}, bot: "ui-qa"}
	url := serve(t, api)
	if id, err := Submit(t.Context(), proposer(t, url, trace1), d); !errors.Is(err, ErrNotAllowed) || id != "" {
		t.Errorf("제안자가 아닌 봇: %q %v", id, err)
	}
	p, err := NewProposer(url, "other-token", trace1)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := Submit(t.Context(), p, d); !errors.Is(err, ErrNotAllowed) || id != "" {
		t.Errorf("틀린 토큰: %q %v", id, err)
	}
	if len(api.recorded) != 0 || api.requests != 2 {
		t.Errorf("기록 %v, 요청 %d번. 거부된 제안을 다시 보내지 않아야 함", api.recorded, api.requests)
	}
}

// 이슈 만들기가 아니거나 사람이 본 초안과 본문이 다르면 보내지 않는다.
func TestProposeRefusesBeforeSending(t *testing.T) {
	api := &proposalAPI{proposers: []string{"ui-qa"}, bot: "ui-qa"}
	p := proposer(t, serve(t, api), trace1)
	for name, change := range map[string]func(*Draft){
		"다른 액션":     func(d *Draft) { d.Action = "open_pr" },
		"다른 정의 버전":  func(d *Draft) { d.ActionVersion = "0000000000000000" },
		"바뀐 본문":     func(d *Draft) { d.Content = append(d.Content, '\n') },
		"없는 본문":     func(d *Draft) { d.Content = nil },
		"다른 첨부 이름":  func(d *Draft) { d.Params.Body = "other.md" },
		"본문이 없는 첨부": func(d *Draft) { d.Attachments = nil },
		"더 붙은 첨부":   func(d *Draft) { d.Attachments = append(d.Attachments, Attachment{Name: "a.log"}) },
	} {
		d := failedDraft(t)
		change(&d)
		if _, err := Submit(t.Context(), p, d); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if api.requests != 0 {
		t.Errorf("요청 %d번", api.requests)
	}
}

func TestProposeAnswers(t *testing.T) {
	const id = "p-0123456789abcdef0123456789abcdef"
	for name, c := range map[string]struct {
		status int
		body   string
		want   error // nil이면 접수됨
		id     string
	}{
		"그사이 승인":     {200, `{"proposal_id":"` + id + `","status":"approved"}`, nil, id},
		"그사이 실행":     {200, `{"proposal_id":"` + id + `","status":"executed"}`, nil, id},
		"그사이 거절":     {200, `{"proposal_id":"` + id + `","status":"rejected"}`, ErrRefused, id},
		"그사이 만료":     {200, `{"proposal_id":"` + id + `","status":"expired"}`, ErrRefused, id},
		"실행이 실패함":    {200, `{"proposal_id":"` + id + `","status":"failed"}`, ErrRefused, id},
		"모르는 상태":     {200, `{"proposal_id":"` + id + `","status":"done"}`, ErrAnswer, ""},
		"틀린 제안 id":   {200, `{"proposal_id":"p-1","status":"pending"}`, ErrAnswer, ""},
		"JSON이 아님":   {200, `<html>`, ErrAnswer, ""},
		"상한":         {422, `{"code":"proposal_refused","proposal_id":"` + id + `","refusal":"limit:per_day"}`, ErrRefused, id},
		"닫힌 제안":      {409, `{"code":"proposal_closed"}`, ErrRefused, ""},
		"틀린 요청":      {400, `{"code":"bad_request"}`, ErrRefused, ""},
		"너무 잦음":      {429, `{}`, ErrUnavailable, ""},
		"게이트웨이 시간초과": {504, `<html>`, ErrUnavailable, ""},
		"리다이렉트":      {307, `{}`, ErrAnswer, ""},
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			url := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			}))
			got, err := Submit(t.Context(), proposer(t, url, trace1), failedDraft(t))
			if got != c.id || !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
				t.Errorf("%q %v, 기대 %q %v", got, err, c.id, c.want)
			}
			if requests != 1 {
				t.Errorf("요청 %d번. 토큰을 다른 주소로 보내지 않아야 함", requests)
			}
		})
	}
}

// 오류는 화면과 로그에 남는다. 토큰, 초안의 내용, 서버가 준 문구를 넣지 않는다.
func TestProposeErrorsHideValues(t *testing.T) {
	d := failedDraft(t)
	for name, body := range map[string]string{
		"코드 자리의 문구": `{"code":"` + d.Params.Title + `"}`,
		"이유 문구":     `{"code":"bad_request","reason":"` + d.Params.Title + `"}`,
	} {
		url := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, body)
		}))
		_, err := Submit(t.Context(), proposer(t, url, trace1), d)
		if err == nil || strings.Contains(err.Error(), d.Params.Title) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProposeUnreachable(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	if _, err := Submit(t.Context(), proposer(t, server.URL, trace1), failedDraft(t)); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), secret) {
		t.Errorf("%v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Submit(ctx, proposer(t, server.URL, trace1), failedDraft(t)); !errors.Is(err, context.Canceled) {
		t.Errorf("취소: %v", err)
	}
}

func TestNewProposerRejects(t *testing.T) {
	for name, c := range map[string][3]string{
		"빈 주소":       {"", secret, trace1},
		"평문 주소":      {"http://ontology.example.com", secret, trace1},
		"사용자 정보":     {"https://u@ontology.example.com", secret, trace1},
		"질의":         {"https://ontology.example.com/?a=b", secret, trace1},
		"빈 토큰":       {"https://ontology.example.com", "", trace1},
		"줄이 바뀌는 토큰":  {"https://ontology.example.com", secret + "\n", trace1},
		"빈 trace":    {"https://ontology.example.com", secret, ""},
		"틀린 trace":   {"https://ontology.example.com", secret, "00-1-2-01"},
		"대문자 trace":  {"https://ontology.example.com", secret, strings.ToUpper(trace1)},
		"루프백이 아닌 IP": {"http://192.0.2.1", secret, trace1},
	} {
		if _, err := NewProposer(c[0], c[1], c[2]); err == nil {
			t.Errorf("%s: 오류가 나야 함", name)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("%s: 오류에 토큰이 있음", name)
		}
	}
	for _, url := range []string{"https://ontology.example.com", "http://127.0.0.1:1", "http://localhost:1"} {
		if _, err := NewProposer(url, secret, trace1); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
}
