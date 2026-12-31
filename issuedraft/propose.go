package issuedraft

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"
)

// 제안을 내지 못한 까닭. ErrUnavailable만 같은 초안을 그대로 다시 보내면 된다.
var (
	ErrNotAllowed  = errors.New("create_issue를 제안할 권한이 없음")
	ErrRefused     = errors.New("제안이 거부되거나 끝남")
	ErrUnavailable = errors.New("제안 API가 접수하지 못함")
	ErrAnswer      = errors.New("제안 API의 응답을 읽을 수 없음")
)

const (
	// proposeTimeout은 온톨로지가 제안 하나를 처리하는 상한 20초보다 길다.
	proposeTimeout = 30 * time.Second
	// maxAnswer는 응답에 든 승인 카드까지 읽는 상한이다.
	maxAnswer = 256 << 10
)

// Proposer는 온톨로지 제안 API에 create_issue를 제안한다. 이슈는 사람이 승인한 뒤 bot-guard가 만든다.
// 요청의 형식은 bot-runtime의 propose와 같다.
type Proposer struct {
	url, token, traceParent string
	client                  *http.Client
}

var _ Publisher = (*Proposer)(nil)

var (
	tokenPattern       = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)
	traceParentPattern = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)
	proposalIDPattern  = regexp.MustCompile(`^p-[0-9a-f]{32}$`)
	answerCodePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]*(:[a-z][a-z0-9_]*)?$`)
)

// NewProposer는 실행 하나의 제안을 내는 Publisher를 만든다.
// token은 그 실행의 propose 범위 토큰, traceParent는 토큰과 같은 실행의 W3C traceparent다.
// 서버가 제안 ID를 trace와 내용으로 정하므로 다시 보낼 때도 같은 traceParent를 써야 제안이 하나다.
func NewProposer(baseURL, token, traceParent string) (*Proposer, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("제안 API 주소는 사용자 정보와 질의가 없는 절대 URL이어야 함")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" &&
		(u.Scheme != "http" || u.Hostname() != "localhost" && !ip.IsLoopback()) {
		return nil, errors.New("제안 API 주소는 https여야 함(http는 루프백만)")
	}
	if !tokenPattern.MatchString(token) {
		return nil, errors.New("제안 토큰이 없거나 형식이 틀림")
	}
	if !traceParentPattern.MatchString(traceParent) {
		return nil, errors.New("traceparent가 없거나 형식이 틀림")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Proposer{u.JoinPath("v1/proposals").String(), token, traceParent, &http.Client{
		Timeout: proposeTimeout, Transport: transport,
		// 따라가면 토큰이 다른 주소로 간다.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

type attachedFile struct {
	Name    string `json:"name"`
	Content []byte `json:"content"`
}

// proposedAction은 ontology의 api/openapi.yaml에 있는 ProposedAction이다.
type proposedAction struct {
	Action       string         `json:"action"`
	Params       Params         `json:"params"`
	Reason       string         `json:"reason"`
	EvidenceRefs []string       `json:"evidence_refs"`
	Attachments  []attachedFile `json:"attachments"`
}

// Propose는 제안을 한 번 보낸다. 다시 보낼지는 부르는 쪽이 ErrUnavailable을 보고 정한다.
// 서버가 기록한 뒤 거부한 제안은 id와 ErrRefused를 함께 돌려준다.
// 오류에는 서버의 코드만 적는다. 이유 문구에는 초안의 내용이 들어 있을 수 있다.
func (p *Proposer) Propose(ctx context.Context, d Draft) (string, error) {
	sum := sha256.Sum256(d.Content)
	switch {
	case d.Action != "create_issue" || d.ActionVersion != ActionVersion:
		return "", inputError("이 판의 create_issue 초안이 아님")
	case !slices.Equal(d.Attachments, []Attachment{{Name: d.Params.Body, SHA256: hex.EncodeToString(sum[:]), Size: len(d.Content)}}):
		return "", inputError("본문이 초안에 적힌 첨부와 다름")
	}
	body, err := json.Marshal(proposedAction{
		Action: d.Action, Params: d.Params, Reason: "화면 QA 실패 조사 이슈(" + d.Params.DedupeKey + ")",
		EvidenceRefs: []string{d.Params.Evidence}, Attachments: []attachedFile{{d.Params.Body, d.Content}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("traceparent", p.traceParent)
	res, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return readAnswer(res.StatusCode, data)
}

func readAnswer(status int, data []byte) (string, error) {
	var answer struct {
		Code       string `json:"code"`
		ProposalID string `json:"proposal_id"`
		Status     string `json:"status"`
		Refusal    string `json:"refusal"`
	}
	unread := json.Unmarshal(data, &answer)
	if !answerCodePattern.MatchString(answer.Code) {
		answer.Code = "" // 모르는 형식의 값을 오류에 옮기지 않는다
	}
	switch {
	case status == http.StatusOK || status == http.StatusUnprocessableEntity && answer.Code == "proposal_refused":
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "", fmt.Errorf("%w: HTTP %d %s", ErrNotAllowed, status, answer.Code)
	case status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout:
		return "", fmt.Errorf("%w: HTTP %d %s", ErrUnavailable, status, answer.Code)
	case status >= 400:
		return "", fmt.Errorf("%w: HTTP %d %s", ErrRefused, status, answer.Code)
	default:
		return "", fmt.Errorf("%w: HTTP %d", ErrAnswer, status)
	}
	if unread != nil || !proposalIDPattern.MatchString(answer.ProposalID) {
		return "", fmt.Errorf("%w: HTTP %d", ErrAnswer, status)
	}
	if status != http.StatusOK {
		if !answerCodePattern.MatchString(answer.Refusal) {
			return "", fmt.Errorf("%w: 제안 %s의 거부 코드", ErrAnswer, answer.ProposalID)
		}
		return answer.ProposalID, fmt.Errorf("%w: %s", ErrRefused, answer.Refusal)
	}
	switch answer.Status {
	case "pending", "approved", "executed":
		return answer.ProposalID, nil
	case "rejected", "expired", "failed":
		return answer.ProposalID, fmt.Errorf("%w: %s", ErrRefused, answer.Status)
	}
	return "", fmt.Errorf("%w: 제안 %s의 상태", ErrAnswer, answer.ProposalID)
}
