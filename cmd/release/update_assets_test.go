package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dex/protocol"
	"dex/updater"
)

func TestUpdateAssetsBindExactNodeAndExplicitNetwork(t *testing.T) {
	staging, output, network := t.TempDir(), t.TempDir(), t.TempDir()
	node := []byte("exact node executable")
	writeTestFile(t, filepath.Join(staging, "dex"), string(node))
	writeTestFile(t, filepath.Join(network, "genesis.json"), `{"chain_id":51999}`)
	paths, err := stageUpdateAssets(staging, output, network, "v1.2.3", strings.Repeat("a", 40), "linux", "amd64", "compatible")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("assets=%v", paths)
	}
	raw, err := os.ReadFile(paths[1])
	if err != nil {
		t.Fatal(err)
	}
	var manifest updater.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(node)
	if manifest.Repository != updater.Repository || manifest.Tag != "v1.2.3" || manifest.Version != "v1.2.3" || manifest.Commit != strings.Repeat("a", 40) ||
		manifest.Asset.SHA256 != hex.EncodeToString(hash[:]) || manifest.Asset.Size != int64(len(node)) || filepath.Base(paths[0]) != manifest.Asset.Name ||
		len(manifest.ChainIDs) != 1 || manifest.ChainIDs[0] != 51999 || manifest.ProtocolVersion != protocol.CurrentVersion || manifest.DatabaseVersion != updater.DatabaseVersion || !manifest.RollbackSafe {
		t.Fatalf("incorrect manifest binding: %+v", manifest)
	}
	writeTestFile(t, filepath.Join(network, "genesis.json"), `{"chain_id":51025}`)
	if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", strings.Repeat("a", 40), "linux", "amd64", "compatible"); err == nil {
		t.Fatal("compatible mode accepted chain 51025 despite compiled protocol upgrades")
	}
	for _, contents := range []string{`{}`, `{"chain_id":0}`, `{"chain_id":`} {
		writeTestFile(t, filepath.Join(network, "genesis.json"), contents)
		if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", strings.Repeat("a", 40), "linux", "amd64", "compatible"); err == nil {
			t.Fatalf("implicit/invalid network accepted: %s", contents)
		}
	}
	if err := os.Remove(filepath.Join(network, "genesis.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", strings.Repeat("a", 40), "linux", "amd64", "compatible"); err == nil {
		t.Fatal("missing genesis accepted")
	}
}

func TestCoordinatedManifestCannotClaimRollbackSafe(t *testing.T) {
	staging, output, network := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(staging, "dex"), "binary")
	writeTestFile(t, filepath.Join(network, "genesis.json"), `{"chain_id":51025}`)
	paths, err := stageUpdateAssets(staging, output, network, "v1.2.3", strings.Repeat("a", 40), "linux", "arm64", "coordinated")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths[1])
	if err != nil {
		t.Fatal(err)
	}
	var manifest updater.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.RolloutMode != "coordinated" || manifest.RollbackSafe {
		t.Fatalf("unsafe coordinated metadata: %+v", manifest)
	}
}

func TestUpdateAssetsEnforceBLS12381ScheduleGate(t *testing.T) {
	staging, output, network := t.TempDir(), t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(staging, "dex"), "binary")
	writeTestFile(t, filepath.Join(network, "genesis.json"), `{"chain_id":51999}`)
	commit := strings.Repeat("a", 40)

	restoreValid := protocol.SetBLS12381ScheduleForTest(51999, 100, 200)
	defer restoreValid()
	if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", commit, "linux", "amd64", "compatible"); err == nil {
		t.Fatal("compatible mode accepted chain with compiled BLS12-381 schedule")
	}
	if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", commit, "linux", "amd64", "coordinated"); err != nil {
		t.Fatalf("coordinated mode rejected valid BLS12-381 schedule: %v", err)
	}
	restoreValid()

	defer protocol.SetBLS12381ScheduleForTest(51999, 100, 150)()
	if _, err := stageUpdateAssets(staging, output, network, "v1.2.3", commit, "linux", "amd64", "coordinated"); err == nil {
		t.Fatal("invalid BLS12-381 schedule accepted by stageUpdateAssets")
	}
}

func TestStageFrontendBuildInputsCopiesOnlyRequiredPublicFiles(t *testing.T) {
	root, workspace := t.TempDir(), t.TempDir()
	inputs := []string{
		"config/genesis.json",
		"shared/assetMetadata.mjs",
		"shared/assetMetadata.d.mts",
		"shared/tokenMetadataUriCases.json",
		"shared/top200TokenIcons.mjs",
		"shared/top200TokenIcons.d.mts",
		"shared/assets/top200-token-icons/example.png",
		"txverify/local20_wallet_actions.json",
	}
	excluded := []string{
		"config/operator.json",
		"shared/private.mjs",
		"shared/assets/other.png",
		"shared/assets/top200-token-icons/README.md",
		"txverify/private.json",
	}
	for _, name := range append(inputs, excluded...) {
		writeTestFile(t, filepath.Join(root, name), name)
	}
	if err := stageFrontendBuildInputs(root, workspace); err != nil {
		t.Fatal(err)
	}
	for _, name := range inputs {
		data, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil || string(data) != name {
			t.Errorf("staged %s = %q, %v", name, data, err)
		}
	}
	for _, name := range excluded {
		if _, err := os.Lstat(filepath.Join(workspace, name)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be excluded, stat error = %v", name, err)
		}
	}
}

func TestReleaseArchiveContainsRuntimeAssetsAndNotices(t *testing.T) {
	staging, explorerDist := t.TempDir(), t.TempDir()
	if err := stageReleaseLegalFiles(filepath.Join("..", ".."), staging); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(staging, "explorer"), "explorer executable")
	writeTestFile(t, filepath.Join(staging, "dex"), "node executable")
	writeTestFile(t, filepath.Join(explorerDist, "index.html"), "frontend")
	if err := stageFrontendAssets(staging, explorerDist); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "release.zip")
	if err := zipTree(staging, archive, "dex"); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	want := map[string]bool{
		"dex/explorer":                     false,
		"dex/explorer_web/dist/index.html": false,
		"dex/dex":                          false,
		"dex/LICENSE":                      false,
		"dex/NOTICE":                       false,
		"dex/shared/assets/top200-token-icons/TRUSTWALLET-LICENSE": false,
	}
	for _, file := range reader.File {
		if strings.HasPrefix(file.Name, "dex/wallet/") {
			t.Errorf("release contains retired browser extension %s", file.Name)
		}
		if _, ok := want[file.Name]; ok {
			if file.FileInfo().IsDir() {
				t.Errorf("expected file at %s", file.Name)
			}
			want[file.Name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("archive missing %s", name)
		}
	}
}

func TestReleaseSourceArchiveUsesOnlyTheSelectedCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if raw, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, raw)
		}
	}
	git("init")
	source := filepath.Join(root, "cmd", "explorer", "main.go")
	writeTestFile(t, source, "committed source")
	git("add", ".")
	git("-c", "user.name=Release Test", "-c", "user.email=release@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "initial")
	commit := gitFullCommit(root)
	writeTestFile(t, source, "newer source")
	untracked := filepath.Join(root, "private", "credentials.txt")
	writeTestFile(t, untracked, "untracked file")
	git("add", "cmd")
	git("-c", "user.name=Release Test", "-c", "user.email=release@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "replacement")
	git("replace", commit, gitFullCommit(root))

	archive := filepath.Join(t.TempDir(), sourceArchiveName("v1.2.3"))
	if err := archiveReleaseSource(root, archive, "v1.2.3", commit); err != nil {
		t.Fatal(err)
	}
	reader, err := zip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got := make(map[string]string)
	for _, file := range reader.File {
		if file.FileInfo().IsDir() {
			continue
		}
		f, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		got[file.Name] = string(data)
	}
	if len(got) != 1 || got["frostbit-v1.2.3/cmd/explorer/main.go"] != "committed source" {
		t.Fatalf("archive contains the wrong source tree: %v", got)
	}
	if err := os.Remove(untracked); err != nil {
		t.Fatal(err)
	}
	git("switch", "--detach", commit)
	if status, err := cleanCommandOutput(root, "git", "status", "--porcelain"); err != nil || len(status) != 0 {
		t.Fatalf("replacement checkout should appear clean with replacements enabled: %s, %v", status, err)
	}
	if err := requireCleanPublishTree(root); err == nil {
		t.Fatal("replacement checkout accepted as exact release source")
	}
}

func TestPublishingRequiresCommittedUnmodifiedSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if raw, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, raw)
		}
	}
	git("init")
	writeTestFile(t, filepath.Join(root, "source.go"), "initial")
	git("add", "source.go")
	git("-c", "user.name=Release Test", "-c", "user.email=release@example.invalid", "-c", "commit.gpgSign=false", "commit", "-m", "initial")
	if err := requireCleanPublishTree(root); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "source.go"), "modified")
	if err := requireCleanPublishTree(root); err == nil {
		t.Fatal("modified source accepted")
	}
	git("checkout", "--", "source.go")
	writeTestFile(t, filepath.Join(root, "untracked.go"), "untracked")
	if err := requireCleanPublishTree(root); err == nil {
		t.Fatal("untracked source accepted")
	}
}
