package virtualusers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ai-workkit/ui-qa/draft"
)

func TestNewLocalModelRejectsExternal(t *testing.T) {
	const addr = "127.0.0.1:11434"
	if _, err := NewLocalModel("ollama", "m", addr); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string][3]string{
		"anthropic":    {"anthropic", "m", addr},
		"openai":       {"openai", "m", addr},
		"no_provider":  {"", "m", addr},
		"cloud_model":  {"ollama", "gpt-oss:120b-cloud", addr},
		"cloud_tag":    {"ollama", "m:cloud", addr},
		"public_ip":    {"ollama", "m", "203.0.113.5:11434"},
		"private_ip":   {"ollama", "m", "10.0.0.5:11434"},
		"any":          {"ollama", "m", "0.0.0.0:11434"},
		"localhost":    {"ollama", "m", "localhost:11434"},
		"host":         {"ollama", "m", "api.example.com:443"},
		"userinfo":     {"ollama", "m", "127.0.0.1:80@example.com:443"},
		"path_in_port": {"ollama", "m", "127.0.0.1:80/x"},
	} {
		if m, err := NewLocalModel(c[0], c[1], c[2]); !errors.Is(err, ErrExternalModel) {
			t.Errorf("%s: %v, %v", name, m, err)
		}
	}
	if _, err := NewLocalModel("ollama", "", addr); err == nil {
		t.Error("빈 모델 이름을 받음")
	}
}

// serve는 답 하나를 돌려주는 OpenAI 호환 서버와 그 서버를 부르는 모델이다.
func serve(t *testing.T, h http.HandlerFunc) *LocalModel {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	m, err := NewLocalModel("ollama", "small", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGenerate(t *testing.T) {
	m := serve(t, func(w http.ResponseWriter, r *http.Request) {
		var got struct {
			Model     string    `json:"model"`
			Messages  []message `json:"messages"`
			MaxTokens int       `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/v1/chat/completions" || got.Model != "small" || got.MaxTokens != 7 ||
			len(got.Messages) != 2 || got.Messages[0] != (message{"system", "s"}) || got.Messages[1] != (message{"user", "u"}) {
			t.Errorf("요청 %s %+v", r.URL.Path, got)
		}
		_, _ = io.WriteString(w, `{"model":"small-q4","choices":[{"message":{"content":"{}"},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":4}}`)
	})
	got, err := m.Generate(t.Context(), draft.Request{System: "s", User: "u", MaxOutputTokens: 7})
	want := draft.Response{
		Text: "{}", Provider: "ollama", RequestModel: "small", ResponseModel: "small-q4", InputTokens: 3, OutputTokens: 4, Truncated: true,
	}
	if err != nil || got != want {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestGenerateFails(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"status":     func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"choices":[{}]}`, http.StatusTeapot) },
		"not_json":   func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hi") },
		"no_choices": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "{}") },
	} {
		if res, err := serve(t, h).Generate(t.Context(), draft.Request{}); err == nil {
			t.Errorf("%s: 통과함 %+v", name, res)
		}
	}
}

// 로컬 서버가 다른 주소로 보내면 화면의 글이 그리로 나간다.
func TestGenerateDoesNotFollowRedirect(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked = true }))
	defer other.Close()
	m := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})
	if _, err := m.Generate(t.Context(), draft.Request{}); !errors.Is(err, ErrExternalModel) || leaked {
		t.Errorf("err %v, 다른 서버가 요청을 받음 %v", err, leaked)
	}
}
