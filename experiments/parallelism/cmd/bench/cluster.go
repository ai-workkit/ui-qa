package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

const (
	cluster      = "uiqa-parallelism"
	node         = cluster + "-control-plane"
	registry     = cluster + "-registry"
	registryAddr = "127.0.0.1:20939"
	image        = registry + ":5000/batch:1"
	// padding은 이미지에 더하는 압축되지 않는 파일의 크기다. 실행 파일만 있으면 받는 시간이 거의 0이다.
	padding = 300 << 20
)

// kindConfig는 노드가 배치에 내줄 자원을 CPU 4개, 메모리 약 6GiB로 맞춘다.
// kubelet은 도커가 건 한도가 아니라 가상 머신 전체의 자원을 보므로 나머지를 예약으로 뺀다.
const kindConfig = `kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    kubeadmConfigPatches:
      - |
        kind: KubeletConfiguration
        apiVersion: kubelet.config.k8s.io/v1beta1
        systemReserved: {cpu: "%d", memory: %dMi}
`

const (
	nodeCPU      = 4
	nodeMemoryMi = 6144
)

func command(ctx context.Context, stdin io.Reader, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// up은 클러스터, 이미지 저장소, 배치 이미지를 만든다. 저장소 루트에서 실행한다.
func up(ctx context.Context, stdout io.Writer) (err error) {
	info, err := command(ctx, nil, "docker", "info", "--format", "{{.NCPU}} {{.MemTotal}}")
	if err != nil {
		return err
	}
	var cpus, memory int
	if _, err := fmt.Sscan(info, &cpus, &memory); err != nil {
		return fmt.Errorf("도커의 자원을 읽지 못함: %w", err)
	}
	reserveCPU, reserveMi := cpus-nodeCPU, memory>>20-nodeMemoryMi
	if reserveCPU < 1 || reserveMi < 1 {
		return fmt.Errorf("도커에 CPU %d개와 메모리 %dMi보다 많은 자원이 있어야 함", nodeCPU, nodeMemoryMi)
	}

	dir, err := os.MkdirTemp("", cluster)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()

	// kubeconfig를 임시 폴더에 써서 사용자의 kubectl 설정을 바꾸지 않는다.
	config := fmt.Sprintf(kindConfig, reserveCPU, reserveMi)
	if _, err := command(ctx, strings.NewReader(config), "kind", "create", "cluster", "--name", cluster,
		"--config", "-", "--kubeconfig", filepath.Join(dir, "kubeconfig"), "--wait", "3m"); err != nil {
		return err
	}
	limit := fmt.Sprintf("%dm", nodeMemoryMi)
	if _, err := command(ctx, nil, "docker", "update", "--cpus", strconv.Itoa(nodeCPU),
		"--memory", limit, "--memory-swap", limit, node); err != nil {
		return err
	}
	if _, err := command(ctx, nil, "docker", "run", "-d", "--name", registry, "--network", "kind",
		"-p", registryAddr+":5000", "registry:2"); err != nil {
		return err
	}
	hosts := "/etc/containerd/certs.d/" + registry + ":5000"
	if _, err := command(ctx, strings.NewReader("[host.\"http://"+registry+":5000\"]\n"), "docker", "exec", "-i", node,
		"sh", "-c", "mkdir -p "+hosts+" && cat > "+hosts+"/hosts.toml"); err != nil {
		return err
	}
	if err := buildImage(ctx, dir); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, "준비됨:", cluster)
	return err
}

func buildImage(ctx context.Context, dir string) error {
	arch, err := command(ctx, nil, "docker", "info", "--format", "{{.Architecture}}")
	if err != nil {
		return err
	}
	goarch := map[string]string{"aarch64": "arm64", "arm64": "arm64", "x86_64": "amd64", "amd64": "amd64"}[arch]
	if goarch == "" {
		return fmt.Errorf("모르는 아키텍처 %q", arch)
	}
	if _, err := command(ctx, nil, "env", "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goarch,
		"go", "build", "-o", filepath.Join(dir, "batch"), "./experiments/parallelism/cmd/batch"); err != nil {
		return err
	}
	pad, err := os.Create(filepath.Join(dir, "padding"))
	if err != nil {
		return err
	}
	_, err = io.CopyN(pad, rand.Reader, padding)
	if err := errors.Join(err, pad.Close()); err != nil {
		return err
	}
	dockerfile := "FROM scratch\nCOPY padding /padding\nCOPY batch /batch\nENTRYPOINT [\"/batch\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		return err
	}
	local := registryAddr + "/batch:1"
	if _, err := command(ctx, nil, "docker", "build", "-q", "-t", local, dir); err != nil {
		return err
	}
	_, err = command(ctx, nil, "docker", "push", "-q", local)
	return err
}

// down은 up이 만든 것만 지운다.
func down(ctx context.Context) error {
	_, clusterErr := command(ctx, nil, "kind", "delete", "cluster", "--name", cluster,
		"--kubeconfig", filepath.Join(os.TempDir(), cluster+"-kubeconfig"))
	_, registryErr := command(ctx, nil, "docker", "rm", "-f", "-v", registry)
	_, imageErr := command(ctx, nil, "docker", "image", "rm", "-f", registryAddr+"/batch:1")
	return errors.Join(clusterErr, registryErr, imageErr)
}

// prepareImage는 실행 조건에 맞게 노드의 이미지를 지우거나 받아 둔다.
func prepareImage(ctx context.Context, cold bool) error {
	if !cold {
		_, err := command(ctx, nil, "docker", "exec", node, "crictl", "pull", image)
		return err
	}
	// 앞 실행의 컨테이너가 막 지워진 뒤에는 이미지가 잠깐 쓰이는 중일 수 있다.
	if _, err := command(ctx, nil, "docker", "exec", node, "crictl", "rmi", image); err != nil &&
		!strings.Contains(err.Error(), "no such image") {
		return err
	}
	switch _, err := command(ctx, nil, "docker", "exec", node, "crictl", "inspecti", "-q", image); {
	case err == nil:
		return errors.New("노드의 이미지를 지우지 못함")
	case strings.Contains(err.Error(), "no such image"):
		return nil
	default:
		return err
	}
}

// clock은 노드 시계가 이 컴퓨터보다 얼마나 앞서는지와 그때의 왕복 시간이다.
func clock(ctx context.Context) (offset, rtt time.Duration, err error) {
	for range 7 {
		before := time.Now()
		out, err := command(ctx, nil, "docker", "exec", node, "date", "+%s%N")
		took := time.Since(before)
		if err != nil {
			return 0, 0, err
		}
		ns, err := strconv.ParseInt(out, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		if rtt == 0 || took < rtt {
			offset, rtt = time.Unix(0, ns).Sub(before.Add(took/2).Round(0)), took
		}
	}
	return offset, rtt, nil
}

// api는 클러스터의 HTTP 주소와 인증서를 넣은 클라이언트다.
type api struct {
	base   string
	client *http.Client
}

func connect(ctx context.Context) (api, error) {
	raw, err := command(ctx, nil, "kind", "get", "kubeconfig", "--name", cluster)
	if err != nil {
		return api{}, err
	}
	var config struct {
		Clusters []struct {
			Cluster struct {
				Server string `yaml:"server"`
				CA     string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct {
				Cert string `yaml:"client-certificate-data"`
				Key  string `yaml:"client-key-data"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal([]byte(raw), &config); err != nil {
		return api{}, err
	}
	if len(config.Clusters) != 1 || len(config.Users) != 1 {
		return api{}, errors.New("kubeconfig에 클러스터와 사용자가 하나씩 있어야 함")
	}
	c, u := config.Clusters[0].Cluster, config.Users[0].User
	ca, caErr := base64.StdEncoding.DecodeString(c.CA)
	cert, certErr := base64.StdEncoding.DecodeString(u.Cert)
	key, keyErr := base64.StdEncoding.DecodeString(u.Key)
	if err := errors.Join(caErr, certErr, keyErr); err != nil {
		return api{}, err
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return api{}, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return api{}, errors.New("kubeconfig의 CA를 읽지 못함")
	}
	return api{c.Server, &http.Client{Transport: &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}},
		ForceAttemptHTTP2: true,
	}}}, nil
}

// statusError는 API가 2xx가 아닌 코드로 답한 것이다.
type statusError struct {
	code    int
	message string
}

func (e statusError) Error() string { return e.message }

// call은 응답 본문을 돌려준다. 부르는 쪽이 닫는다.
func (a api) call(ctx context.Context, method, path string, body []byte) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1<<10))
		_ = res.Body.Close()
		return nil, statusError{res.StatusCode, fmt.Sprintf("%s %s: %s: %s", method, path, res.Status, message)}
	}
	return res.Body, nil
}
