package virtualusers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/ai-workkit/ui-qa/demo"
	"github.com/ai-workkit/ui-qa/runner"
)

const maxScreen = 1 << 20

// Element는 화면에서 누르거나 글을 쓸 수 있는 것이다. 쓴 글은 담지 않고 있는지만 남긴다.
type Element struct {
	Index  int    `json:"index"`
	Role   string `json:"role"` // link, button, textbox, select
	Name   string `json:"name"`
	Filled bool   `json:"filled,omitempty"`
}

// Screen은 가상 고객이 보는 화면이다.
type Screen struct {
	Path     string    `json:"path"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Elements []Element `json:"elements"`
}

// Command는 브라우저에 시키는 일이다. Op은 open, click, fill, back이다.
type Command struct {
	Op     string `json:"op"`
	Target int    `json:"target"`
	Text   string `json:"text,omitempty"`
}

// Browser는 화면 하나를 조작하고 바뀐 화면을 돌려준다.
type Browser interface {
	Do(ctx context.Context, c Command) (Screen, error)
}

// Chromium은 browser.ts 프로세스로 실제 브라우저를 조작하는 Browser다.
type Chromium struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Scanner
}

// StartChromium은 127.0.0.1의 데모 주소만 여는 브라우저를 띄운다. script는 browser.ts의 경로다.
func StartChromium(ctx context.Context, script, demoAddr, testID string) (*Chromium, error) {
	if err := demo.CheckAddr(demoAddr); err != nil {
		return nil, err
	}
	cmd := runner.Command(ctx, "node", script, demoAddr, testID)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	lines := bufio.NewScanner(out)
	lines.Buffer(nil, maxScreen)
	return &Chromium{cmd: cmd, in: in, out: lines}, nil
}

// Do는 c를 보내고 화면 한 줄을 읽는다. ctx는 StartChromium의 것을 따른다.
func (b *Chromium) Do(_ context.Context, c Command) (Screen, error) {
	if err := json.NewEncoder(b.in).Encode(c); err != nil {
		return Screen{}, err
	}
	if !b.out.Scan() {
		return Screen{}, errors.Join(errors.New("브라우저 프로세스가 답하지 않고 끝남"), b.out.Err())
	}
	var reply struct {
		Screen
		Error string `json:"error"`
	}
	if err := json.Unmarshal(b.out.Bytes(), &reply); err != nil {
		return Screen{}, err
	}
	if reply.Error != "" {
		return Screen{}, fmt.Errorf("브라우저: %s", reply.Error)
	}
	return reply.Screen, nil
}

// Close는 브라우저를 닫고 프로세스가 끝나기를 기다린다.
func (b *Chromium) Close() error { return errors.Join(b.in.Close(), b.cmd.Wait()) }
