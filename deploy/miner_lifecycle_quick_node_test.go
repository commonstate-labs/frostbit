package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

                                                                           
                                                                               
                                                      
type lifecycleQuickFixture struct {
	sh, script, capture, trace, secret, stateDir, address, image string
	env                                                          []string
}

func newLifecycleQuickFixture(t *testing.T) lifecycleQuickFixture {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is unavailable")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	f := lifecycleQuickFixture{
		sh: sh, script: filepath.Join(dir, "quick-node.sh"),
		capture: filepath.Join(dir, "run.args"), trace: filepath.Join(dir, "docker.calls"),
		address: "0x" + strings.Repeat("12", 20), image: "sha256:" + strings.Repeat("ab", 32),
	}
	stateRoot, secretRoot := filepath.Join(dir, "state"), filepath.Join(dir, "secrets")
	stateDir := filepath.Join(stateRoot, f.address)
	f.stateDir = stateDir
	if err := os.MkdirAll(filepath.Join(stateDir, "attempt"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"image_id": f.image, "image": "registry.example/node@" + f.image, "reward_address": f.address, "config_digest": "configdigest", "container_network": "publish"} {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.secret = filepath.Join(secretRoot, f.address, "private_key")
	body := readDeploymentFile(t, "quick-node.sh")
	                                                                            
	                                                                  
	for _, path := range []string{stateRoot, secretRoot} {
		if strings.Contains(path, "'") {
			t.Fatal("test path contains a shell quote")
		}
	}
	body = strings.Replace(body, "STATE_ROOT=/var/lib/frostbit-quick-node", "STATE_ROOT='"+filepath.ToSlash(stateRoot)+"'", 1)
	body = strings.Replace(body, "SECRET_ROOT=/opt/frostbit/secrets", "SECRET_ROOT='"+filepath.ToSlash(secretRoot)+"'", 1)
	if err := os.WriteFile(f.script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	writeExecutableFixture(t, bin, "id", "#!/bin/sh\n[ \"$1\" = -u ] || exit 97\nprintf '0\\n'\n")
	writeExecutableFixture(t, bin, "chown", "#!/bin/sh\n[ \"$#\" -eq 2 ] && [ \"$1\" = 65532:65532 ] && [ -f \"$2\" ] || exit 97\n")
	writeExecutableFixture(t, bin, "docker", `#!/bin/sh
printf '<%s>' "$@" >> "$QUICK_TEST_TRACE"
printf '\n' >> "$QUICK_TEST_TRACE"
case "$1" in
info) exit 0 ;;
container) [ "$2" = inspect ] && [ "$3" = frostbit-node ] || exit 97; exit 0 ;;
image) [ "$2" = inspect ] || exit 97; printf '%s\n' "$QUICK_TEST_IMAGE" ;;
cp)
  [ "${QUICK_TEST_CONFIG_MISSING:-0}" = 0 ] || exit 1
  [ "$2" = "frostbit-node:/data/$QUICK_TEST_ADDRESS/miner-cli.json" ] || exit 97
  printf '{"schema_version":1,"token":"test-local-capability"}\n' > "$3"
  ;;
inspect)
  [ "$2" = --format ] && [ "$4" = frostbit-node ] || exit 97
  case "$3" in
    *org.frostbit.miner-address*) printf '%s\n' "$QUICK_TEST_ADDRESS" ;;
    *org.frostbit.chain-id*) printf '50120\n' ;;
    *org.frostbit.image-id*) printf '%s\n' "$QUICK_TEST_IMAGE" ;;
    *org.frostbit.advertise-endpoint*) printf '8.8.4.4:6000\n' ;;
    *org.frostbit.config-digest*) printf 'configdigest\n' ;;
    *org.frostbit.container-network*) printf 'publish\n' ;;
    '{{.HostConfig.NetworkMode}}') printf 'bridge\n' ;;
    '{{json .HostConfig.PortBindings}}') printf '{}\n' ;;
    '{{.State.Status}}') printf '%s\n' "${QUICK_TEST_NODE_STATE:-running}" ;;
    '{{.Image}}') printf '%s\n' "$QUICK_TEST_IMAGE" ;;
    *) printf 'unexpected docker inspect\n' >&2; exit 97 ;;
  esac
  ;;
run) printf '%s\n' "$@" > "$QUICK_TEST_CAPTURE"; exit "${QUICK_TEST_EXIT_CODE:-0}" ;;
*) printf 'unexpected docker operation\n' >&2; exit 97 ;;
esac
`)
	f.env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"QUICK_TEST_TRACE="+f.trace, "QUICK_TEST_CAPTURE="+f.capture,
		"QUICK_TEST_ADDRESS="+f.address, "QUICK_TEST_IMAGE="+f.image)
	return f
}

func (f lifecycleQuickFixture) run(t *testing.T, overrides []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(f.sh, append([]string{f.script}, args...)...)
	cmd.Env = append(append([]string{}, f.env...), overrides...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return string(out), exit.ExitCode()
	}
	t.Fatalf("run shell: %v", err)
	return "", -1
}

func (f lifecycleQuickFixture) args(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(f.capture)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMinerLifecycleQuickNodeStatusUsesOnlyLocalRPCConfig(t *testing.T) {
	f := newLifecycleQuickFixture(t)
	                                                                         
	                                                        
	if out, code := f.run(t, nil, "status", "--json", "--watch", "--wait=1s"); code != 0 {
		t.Fatalf("status without key/Explorer: code=%d %s", code, out)
	}
	args := f.args(t)
	for _, want := range []string{"\nstatus\n", "--network\ncontainer:frostbit-node", "dst=/run/miner/miner-cli.json,readonly", "dst=/state,readonly", "--address=" + f.address, "--expected-chain-id=50120", "--json", "--watch", "--wait=1s"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	for _, bad := range []string{"private_key", "frost_wrap", "--private-key", "\nexit\n", "explorer", "dst=/data", "runtime/tls", "test-local-capability"} {
		if strings.Contains(args, bad) {
			t.Errorf("status exposed signing input %q: %s", bad, args)
		}
	}
	assertQuickLifecycleNoProcessControl(t, f)
	assertQuickLifecycleConfigCleaned(t, f)
}

func TestMinerLifecycleQuickNodeExitPreservesPendingResultAndNarrowSecretMount(t *testing.T) {
	for _, result := range []int{0, 2} {
		t.Run(strconv.Itoa(result), func(t *testing.T) {
			f := newLifecycleQuickFixture(t)
			if err := os.MkdirAll(filepath.Dir(f.secret), 0700); err != nil {
				t.Fatal(err)
			}
			secret := strings.Repeat("cd", 32)
			if err := os.WriteFile(f.secret, []byte(secret+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			out, code := f.run(t, []string{"QUICK_TEST_EXIT_CODE=" + strconv.Itoa(result)}, "exit", "--json", "--wait=10s")
			if code != result {
				t.Fatalf("exit result lost: got=%d want=%d %s", code, result, out)
			}
			args := f.args(t)
			for _, want := range []string{"\nexit\n", "--name\nfrostbit-miner-exit-" + f.address, "--network\ncontainer:frostbit-node", "dst=/run/miner/miner-cli.json,readonly", "dst=/run/secrets/dex-miner/private_key,readonly", "dst=/state\n", "--address=" + f.address, "--expected-chain-id=50120", "--wait=10s"} {
				if !strings.Contains(args, want) {
					t.Errorf("missing %q in %s", want, args)
				}
			}
			if strings.Count(args, "--mount\n") != 3 {
				t.Fatalf("unexpected mount scope: %s", args)
			}
			if strings.Contains(args, "dst=/run/secrets/dex-miner,") || strings.Contains(args, "frost_wrap") || strings.Contains(args, secret) || strings.Contains(out, secret) {
				t.Fatalf("exit exposed extra secret material: args=%s output=%s", args, out)
			}
			assertQuickLifecycleNoProcessControl(t, f)
			assertQuickLifecycleConfigCleaned(t, f)
		})
	}
}

func TestMinerLifecycleQuickNodeRejectsAmbiguousFlagsAndMetadataBeforeRun(t *testing.T) {
	cases := []struct {
		name            string
		overrides, args []string
	}{
		{"alternate-journal", nil, []string{"exit", "--state-file=/tmp/other"}},
		{"alternate-address", nil, []string{"exit", "--address=0x123"}},
		{"alternate-config", nil, []string{"exit", "--config=/tmp/other"}},
		{"exit-watch", nil, []string{"exit", "--watch"}},
		{"unknown-flag", nil, []string{"status", "--force"}},
		{"bad-identity", []string{"QUICK_TEST_ADDRESS=../../outside"}, []string{"status"}},
		{"bad-image", []string{"QUICK_TEST_IMAGE=sha256:another"}, []string{"status"}},
		{"node-stopped", []string{"QUICK_TEST_NODE_STATE=exited"}, []string{"status"}},
		{"missing-local-config", []string{"QUICK_TEST_CONFIG_MISSING=1"}, []string{"status"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newLifecycleQuickFixture(t)
			if out, code := f.run(t, tc.overrides, tc.args...); code == 0 {
				t.Fatalf("invalid command accepted: %s", out)
			}
			if _, err := os.Stat(f.capture); !os.IsNotExist(err) {
				t.Fatalf("Docker ran despite invalid input: %v", err)
			}
			assertQuickLifecycleNoProcessControl(t, f)
			assertQuickLifecycleConfigCleaned(t, f)
		})
	}
}

func TestMinerLifecycleQuickNodeRegistrationUsesRunningNodeConfig(t *testing.T) {
	f := newLifecycleQuickFixture(t)
	if err := os.MkdirAll(filepath.Dir(f.secret), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.secret, []byte(strings.Repeat("cd", 32)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, code := f.run(t, nil, "register", "--confirm-ready"); code != 0 {
		t.Fatalf("registration without Explorer: code=%d %s", code, out)
	}
	args := f.args(t)
	for _, want := range []string{"\nregister\n--confirm-ready", "--network\ncontainer:frostbit-node", "dst=/run/miner/miner-cli.json,readonly", "--address=" + f.address, "--expected-chain-id=50120", "--endpoint=8.8.4.4:6000"} {
		if !strings.Contains(args, want) {
			t.Errorf("missing %q in %s", want, args)
		}
	}
	for _, bad := range []string{"explorer", "dst=/data", "runtime/tls", "test-local-capability"} {
		if strings.Contains(args, bad) {
			t.Errorf("excess registration input %q: %s", bad, args)
		}
	}
	assertQuickLifecycleNoProcessControl(t, f)
	assertQuickLifecycleConfigCleaned(t, f)
}

func assertQuickLifecycleConfigCleaned(t *testing.T, f lifecycleQuickFixture) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(f.stateDir, ".miner-cli.*"))
	if err != nil || len(paths) != 0 {
		t.Fatalf("local capability snapshot left behind: %v %v", paths, err)
	}
}

func assertQuickLifecycleNoProcessControl(t *testing.T, f lifecycleQuickFixture) {
	t.Helper()
	trace, err := os.ReadFile(f.trace)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"<stop>", "<pause>", "<kill>", "<restart>", "<rm>", "<exec>"} {
		if strings.Contains(string(trace), forbidden) {
			t.Fatalf("unexpected process mutation %s: %s", forbidden, trace)
		}
	}
}
