// Command demo는 데모 상점을 127.0.0.1에 띄우고 서버 로그를 파일에 쓴다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ai-workkit/ui-qa/demo"
)

const (
	exitOK    = 0
	exitFail  = 1
	exitUsage = 2
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run은 ctx가 끝날 때까지 서버를 돌린다.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) (code int) {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", "", "127.0.0.1:<포트> (필수)")
	logPath := fs.String("log", "", "새로 만들 서버 로그 파일 (필수)")
	clicksPath := fs.String("clicks", "", "새로 만들 클릭 기록 파일. 적으면 화면에서 클릭을 모은다")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 || *addr == "" || *logPath == "" {
		fs.Usage()
		return exitUsage
	}
	fail := func(c int, err error) int {
		_, _ = fmt.Fprintln(stderr, "demo:", err) // stderr 쓰기 실패는 알릴 곳이 없음
		return c
	}
	if err := demo.CheckAddr(*addr); err != nil {
		return fail(exitUsage, err)
	}
	// 포트를 먼저 잡는다. 포트 충돌로 끝난 실행은 로그 파일을 남기지 않는다.
	ln, err := net.Listen("tcp4", *addr)
	if err != nil {
		return fail(exitFail, err)
	}
	defer func() { _ = ln.Close() }() // Serve가 이미 닫은 뒤에는 오류가 남
	closing := func(f *os.File) {
		if err := f.Close(); err != nil {
			code = fail(exitFail, err)
		}
	}
	f, err := createNew(*logPath)
	if err != nil {
		return fail(exitFail, err)
	}
	defer closing(f)
	handler := demo.New(f)
	if *clicksPath != "" {
		clicks, err := createNew(*clicksPath)
		if err != nil {
			return fail(exitFail, err)
		}
		defer closing(clicks)
		handler = demo.NewCollecting(f, clicks)
	}

	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	if _, err := fmt.Fprintf(stdout, "listening %s\n", ln.Addr()); err != nil {
		return fail(exitFail, err)
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return fail(exitFail, err)
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fail(exitFail, errors.Join(err, srv.Close()))
	}
	return exitOK
}

// createNew는 이미 있는 파일을 열지 않는다. 앞 실행의 줄이 섞이면 같은 이벤트가 두 번 있는 것으로 판정된다.
func createNew(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
}
