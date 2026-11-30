//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeAndPushDeliversFD3FD4AndUnlinksSocket(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "dex-fd-launch")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build launcher: %v %s", err, out)
	}
	helper := filepath.Join(tmp, "check-fds.sh")
	script := "#!/bin/sh\nset -eu\nprintf 'ARGS=%s\\n' \"$*\"\nprintf 'FD3=%s\\n' \"$(cat <&3)\"\nprintf 'FD4=%s\\n' \"$(cat <&4)\"\n"
	if err := os.WriteFile(helper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	sharesDir := filepath.Join(tmp, "shares")
	if err := os.Mkdir(sharesDir, 0700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(tmp, "launch.sock")
	serve := exec.Command(bin, "serve", "--socket", sock, "--timeout", "10s", "--target-bin", helper, "--genesis-shares-dir", sharesDir, "--", "--config-dir", "/opt/dex/config")
	outCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		out, err := serve.CombinedOutput()
		outCh <- string(out)
		errCh <- err
	}()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	priv := strings.Repeat("12", 32)
	wrap := strings.Repeat("34", 32)
	push := exec.Command(bin, "push", "--socket", sock, "--has-wrap-key", "--import-genesis")
	push.Stdin = strings.NewReader(priv + "\n" + wrap + "\n")
	if out, err := push.CombinedOutput(); err != nil {
		t.Fatalf("push failed: %v %s", err, out)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("serve failed: %v out=%s", err, <-outCh)
	}
	out := <-outCh
	if !strings.Contains(out, "FD3="+priv) || !strings.Contains(out, "FD4="+wrap) || !strings.Contains(out, "--frost-genesis-shares-dir="+sharesDir) {
		t.Fatalf("unexpected exec output: %s", out)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket not unlinked after exec: %v", err)
	}
	_ = fmt.Sprint(out)
}
