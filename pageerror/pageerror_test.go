package pageerror

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func archive(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "trace.zip")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(out)
	for name, text := range files {
		f, err := w.Create(name)
		if err == nil {
			_, err = f.Write([]byte(text))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// fixture는 Playwright 1.66.1이 남긴 줄에서 로컬 경로가 든 줄과 필드를 뺀 것이다.
func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRead(t *testing.T) {
	got, err := Read(archive(t, map[string]string{
		"test.trace": fixture(t, "runner.trace"), "1-trace.trace": fixture(t, "page.trace"), "1-trace.network": "{",
	}))
	want := []Error{{"TypeError", "합계 계산 실패", "/cart.js", 12}, {Message: "Object"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("errors = %+v, err = %v", got, err)
	}
	if s := got[0].String(); s != "TypeError: 합계 계산 실패 (/cart.js:12)" {
		t.Errorf("String = %q", s)
	}
}

func TestReadNoErrors(t *testing.T) {
	got, err := Read(archive(t, map[string]string{"test.trace": fixture(t, "runner.trace")}))
	if err != nil || len(got) != 0 {
		t.Fatalf("errors = %+v, err = %v", got, err)
	}
}

// 읽지 못한 것을 오류 0건으로 세면 안 된다.
func TestReadRefuses(t *testing.T) {
	page := fixture(t, "page.trace")
	for name, files := range map[string]map[string]string{
		"no_trace":      {"1-trace.network": "{}"},
		"empty":         {"a.trace": ""},
		"other_version": {"a.trace": strings.ReplaceAll(page, PlaywrightVersion, "1.67.0")},
		"no_header":     {"a.trace": page[strings.Index(page, "\n")+1:]},
		"cut":           {"a.trace": page[:len(page)-20]},
		"one_of_two":    {"a.trace": page, "b.trace": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Read(archive(t, files)); err == nil || got != nil {
				t.Fatalf("errors = %+v, err = %v", got, err)
			}
		})
	}
	if _, err := Read(filepath.Join(t.TempDir(), "none.zip")); err == nil {
		t.Error("없는 파일을 읽음")
	}
}

func TestReadLimit(t *testing.T) {
	page := fixture(t, "page.trace")
	path := archive(t, map[string]string{"a.trace": page, "b.trace": page})
	if _, err := read(path, int64(2*len(page)+1)); err != nil {
		t.Fatal(err)
	}
	// 상한은 파일마다가 아니라 합이다.
	if _, err := read(path, int64(len(page)+10)); err == nil || !strings.Contains(err.Error(), "상한") {
		t.Fatalf("err = %v", err)
	}
}

// Playwright를 올리면 실패한다. PlaywrightVersion의 주석대로 형식을 확인한 뒤 함께 고친다.
func TestPlaywrightVersion(t *testing.T) {
	data, err := os.ReadFile("../e2e/package.json")
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if got := p.DevDependencies["@playwright/test"]; got != PlaywrightVersion {
		t.Fatalf("e2e의 Playwright는 %s인데 trace 형식은 %s에서 확인함", got, PlaywrightVersion)
	}
}
