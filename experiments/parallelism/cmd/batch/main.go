// Command batch는 실험용 배치다. 준비, 정해진 양의 계산, 외부 응답 대기를 하고 시각을 남긴다.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

const (
	prepare = 500 * time.Millisecond
	// blocks는 계산량이다. 시간이 아니라 양을 고정해야 CPU가 모자랄 때 느려진다.
	blocks  = 2600
	waiting = time.Second
)

// Stamp의 시각은 유닉스 나노초다.
type stamp struct {
	Start int64 `json:"start"`
	Ready int64 `json:"ready,omitempty"`
	End   int64 `json:"end,omitempty"`
}

func main() {
	s := stamp{Start: time.Now().UnixNano()}
	show(s)
	time.Sleep(prepare)
	s.Ready = time.Now().UnixNano()
	show(s)

	block := make([]byte, 1<<20)
	for range blocks {
		sum := sha256.Sum256(block)
		copy(block, sum[:])
	}
	time.Sleep(waiting)

	s.End = time.Now().UnixNano()
	data := show(s)
	if err := os.WriteFile("/dev/termination-log", data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "종료 기록을 쓰지 못함:", err)
		os.Exit(1)
	}
}

// show는 도중에 멈춰도 어디까지 갔는지 알 수 있게 로그에 한 줄을 쓴다.
func show(s stamp) []byte {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err) // 정수만 담음
	}
	fmt.Println(string(data))
	return data
}
