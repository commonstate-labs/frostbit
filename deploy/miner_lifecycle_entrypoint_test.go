package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLifecycleEntrypointStatusWithoutSecretAndExitWithFixedJournal(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is unavailable")
	}
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	node := writeExecutableFixture(t, dir, "node", "#!/bin/sh\nexit 0\n")
	register := writeExecutableFixture(t, dir, "register", `#!/bin/sh
printf '%s\n' "$@" > "$ENTRYPOINT_CAPTURE"
case "$1" in
exit) IFS= read -r ignored <&3; printf 'read-fd3\n' >> "$ENTRYPOINT_CAPTURE" ;;
esac
`)
	secret := filepath.Join(dir, "secret")
	env := append(os.Environ(), "DEX_NODE_BIN="+node, "DEX_MINER_REGISTER_BIN="+register,
		"DEX_PRIVATE_KEY_FILE="+secret, "ENTRYPOINT_CAPTURE="+capture)
	run := func(args ...string) (string, error) {
		cmd := exec.Command(sh, append([]string{"container-node-entrypoint.sh"}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("status", "--address=0x123", "--json"); err != nil {
		t.Fatalf("public status required a secret: %v %s", err, out)
	}
	args, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(args), "--state-file=/state/exit.json") || !strings.Contains(string(args), "--config=/run/miner/miner-cli.json") || strings.Contains(string(args), "private-key") {
		t.Fatalf("unexpected status arguments: %s", args)
	}
	if out, err := run("exit", "--address=0x123"); err == nil || !strings.Contains(out, "secret file is unavailable") {
		t.Fatalf("exit without key: %v %s", err, out)
	}
	secretValue := strings.Repeat("ab", 32)
	if err := os.WriteFile(secret, []byte(secretValue+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("exit", "--address=0x123", "--wait=2m"); err != nil {
		t.Fatalf("exit failed: %v %s", err, out)
	}
	args, _ = os.ReadFile(capture)
	for _, want := range []string{"exit\n", "--config=/run/miner/miner-cli.json", "--private-key-fd=3", "--state-file=/state/exit.json", "read-fd3"} {
		if !strings.Contains(string(args), want) {
			t.Fatalf("missing %s in %s", want, args)
		}
	}
	if strings.Contains(string(args), secretValue) {
		t.Fatal("secret leaked in arguments")
	}
	for _, flag := range []string{"--config=/tmp/other", "--state-file=/tmp/other", "--private-key-fd=8", "--keystore=/tmp/key", "--password-fd=8"} {
		if out, err := run("exit", flag); err == nil {
			t.Fatalf("managed flag accepted: %s %s", flag, out)
		}
	}
}
