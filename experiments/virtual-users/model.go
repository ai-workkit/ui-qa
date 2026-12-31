package virtualusers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ai-workkit/ui-qa/demo"
	"github.com/ai-workkit/ui-qa/draft"
)

const (
	modelTimeout  = 2 * time.Minute
	maxModelReply = 1 << 20
)

// ErrExternalModel은 이 기계 밖의 모델을 쓰려는 설정이다.
var ErrExternalModel = errors.New("외부 모델은 쓰지 않음")

// localProviders는 이 기계에서 모델을 돌리는 서버의 이름이다. 여기 없는 이름은 외부로 본다.
var localProviders = []string{"llama_cpp", "lm_studio", "ollama", "vllm"}

// externalProviders는 provider가 외부면 그 이름을 돌려준다. record.Span.Validate에 넘긴다.
func externalProviders(provider string) []string {
	if slices.Contains(localProviders, provider) {
		return nil
	}
	return []string{provider}
}

// LocalModel은 127.0.0.1의 OpenAI 호환 서버를 부르는 draft.Model이다.
type LocalModel struct {
	provider, name, url string
	client              *http.Client
}

// NewLocalModel은 설정이 이 기계의 모델인지 확인한다. 아니면 ErrExternalModel이다.
func NewLocalModel(provider, name, addr string) (*LocalModel, error) {
	if externalProviders(provider) != nil {
		return nil, fmt.Errorf("%w: 제공자 %q, 받는 것 %s", ErrExternalModel, provider, strings.Join(localProviders, ", "))
	}
	if name == "" {
		return nil, errors.New("모델 이름이 비어 있음")
	}
	// Ollama는 이름이 cloud로 끝나는 모델의 입력을 로컬 서버를 거쳐 ollama.com으로 보낸다.
	if strings.HasSuffix(name, "-cloud") || strings.HasSuffix(name, ":cloud") {
		return nil, fmt.Errorf("%w: 클라우드 모델 %q", ErrExternalModel, name)
	}
	if err := demo.CheckAddr(addr); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrExternalModel, err)
	}
	return &LocalModel{
		provider: provider, name: name, url: "http://" + addr + "/v1/chat/completions",
		client: &http.Client{
			Transport: &http.Transport{}, // 환경 변수의 프록시를 쓰지 않는다
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return fmt.Errorf("%w: 모델 서버가 다른 주소로 보냄", ErrExternalModel)
			},
		},
	}, nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Generate는 모델을 한 번 부른다.
func (m *LocalModel) Generate(ctx context.Context, req draft.Request) (_ draft.Response, err error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		"model":           m.name,
		"messages":        []message{{"system", req.System}, {"user", req.User}},
		"max_tokens":      req.MaxOutputTokens,
		"response_format": map[string]string{"type": "json_object"},
		"stream":          false,
	})
	if err != nil {
		return draft.Response{}, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(body))
	if err != nil {
		return draft.Response{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	res, err := m.client.Do(r)
	if err != nil {
		return draft.Response{}, err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return draft.Response{}, fmt.Errorf("모델 서버 응답 %s", res.Status)
	}
	// 잘린 응답은 JSON 오류가 된다.
	data, err := io.ReadAll(io.LimitReader(res.Body, maxModelReply))
	if err != nil {
		return draft.Response{}, err
	}
	var reply struct {
		Model   string `json:"model"`
		Choices []struct {
			Message      message `json:"message"`
			FinishReason string  `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return draft.Response{}, fmt.Errorf("모델 서버 응답: %w", err)
	}
	if len(reply.Choices) != 1 {
		return draft.Response{}, fmt.Errorf("모델 서버 응답의 choices가 %d개", len(reply.Choices))
	}
	return draft.Response{
		Text: reply.Choices[0].Message.Content, Truncated: reply.Choices[0].FinishReason == "length",
		Provider: m.provider, RequestModel: m.name, ResponseModel: reply.Model,
		InputTokens: reply.Usage.Prompt, OutputTokens: reply.Usage.Completion,
	}, nil
}
