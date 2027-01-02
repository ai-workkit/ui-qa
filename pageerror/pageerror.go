// Package pageerror는 Playwright trace에서 화면이 처리하지 못한 JavaScript 오류를 읽는다.
package pageerror

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

// PlaywrightVersion은 trace의 형식을 확인한 판이다. trace는 Playwright의 내부 형식이라 판이 오르면 말없이 바뀔 수 있다.
// 올릴 때는 새 판으로 오류를 내는 화면을 돌려 pageError 줄의 모양을 확인하고 testdata를 고친다.
const PlaywrightVersion = "1.66.1"

// maxTrace는 zip에서 푼 .trace 파일의 합이다. DOM 사본이 들어 있어 보고서보다 크다.
const maxTrace = 256 << 20

// Error는 화면에서 난 오류 하나다. 이름과 글은 대상 화면에서 온 문구다.
type Error struct {
	Name, Message string
	Path          string // 스크립트 주소의 경로. 호스트와 쿼리는 뺀다
	Line          int    // 1부터
}

func (e Error) String() string {
	s := e.Message
	if e.Name != "" {
		s = e.Name + ": " + s
	}
	if e.Path != "" {
		s += fmt.Sprintf(" (%s:%d)", e.Path, e.Line)
	}
	return s
}

type event struct {
	Type              string `json:"type"`
	PlaywrightVersion string `json:"playwrightVersion"`
	Method            string `json:"method"`
	Params            struct {
		Error struct {
			Error *struct {
				Name    string `json:"name"`
				Message string `json:"message"`
			} `json:"error"`
			Value json.RawMessage `json:"value"`
		} `json:"error"`
		Location struct {
			URL  string `json:"url"`
			Line int    `json:"line"` // 0부터
		} `json:"location"`
	} `json:"params"`
}

// Read는 trace.zip에서 오류를 나온 순서대로 읽는다.
// 읽지 못한 trace와 확인하지 않은 판은 오류가 없는 것과 구분하도록 err로 돌려준다.
func Read(path string) ([]Error, error) { return read(path, maxTrace) }

func read(path string, limit int64) (found []Error, err error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, archive.Close()) }()
	traces := 0
	rest := &io.LimitedReader{N: limit}
	for _, f := range archive.File {
		if !strings.HasSuffix(f.Name, ".trace") {
			continue
		}
		traces++
		errs, err := readTrace(f, rest)
		if rest.N <= 0 {
			return nil, fmt.Errorf("trace가 상한 %d바이트를 넘음", limit)
		}
		if err != nil {
			return nil, fmt.Errorf("%q: %w", f.Name, err)
		}
		found = append(found, errs...)
	}
	if traces == 0 {
		return nil, errors.New(".trace 파일이 없음")
	}
	return found, nil
}

func readTrace(f *zip.File, rest *io.LimitedReader) (found []Error, err error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	rest.R = r
	dec := json.NewDecoder(rest)
	for first := true; ; first = false {
		var e event
		if err := dec.Decode(&e); errors.Is(err, io.EOF) && !first {
			return found, nil
		} else if err != nil {
			return nil, err
		}
		if first && (e.Type != "context-options" || e.PlaywrightVersion != PlaywrightVersion) {
			return nil, fmt.Errorf("trace의 Playwright 판 %q는 확인한 판 %s가 아님", e.PlaywrightVersion, PlaywrightVersion)
		}
		if e.Type == "event" && e.Method == "pageError" {
			found = append(found, e.pageError())
		}
	}
}

func (e event) pageError() Error {
	var out Error
	if thrown := e.Params.Error.Error; thrown != nil {
		out.Name, out.Message = thrown.Name, thrown.Message
	} else {
		out.Message = string(e.Params.Error.Value)
	}
	// data: 주소처럼 경로가 없는 주소는 비워 둔다.
	if u, err := url.Parse(e.Params.Location.URL); err == nil && u.Path != "" {
		out.Path, out.Line = u.Path, e.Params.Location.Line+1
	}
	return out
}
