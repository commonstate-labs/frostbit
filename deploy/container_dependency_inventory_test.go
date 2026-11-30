package deploy

import (
	"context"
	"os/exec"
	"sort"
	"strings"
	"testing"
	"time"
)

func missingContainerRoots(dockerfile, ignore string, imports []string) []string {
	missing := map[string]bool{}
	for _, path := range imports {
		if !strings.HasPrefix(path, "dex/") {
			continue
		}
		root := strings.Split(strings.TrimPrefix(path, "dex/"), "/")[0]
		copyLine, allowLine := "COPY "+root+" ./"+root, "!"+root+"/**"
		if root == "cmd" {
			parts := strings.Split(strings.TrimPrefix(path, "dex/"), "/")
			entry := strings.Join(parts[:2], "/")
			copyLine, allowLine = "COPY "+entry+" ./"+entry, "!"+entry+"/**"
		} else if root == "config" {
			copyLine, allowLine = "COPY config/*.go ./config/", "!config/*.go"
		}
		if !strings.Contains("\n"+dockerfile+"\n", "\n"+copyLine+"\n") || !strings.Contains("\n"+ignore+"\n", "\n"+allowLine+"\n") {
			missing[root] = true
		}
	}
	result := make([]string, 0, len(missing))
	for root := range missing {
		result = append(result, root)
	}
	sort.Strings(result)
	return result
}

func TestContainerCopiesProductionDependencyClosure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-mod=readonly", "-buildvcs=false", "-deps", "-f", "{{.ImportPath}}", "./cmd/main", "./cmd/explorer", "./cmd/miner-register")
	cmd.Dir = ".."
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("derive production dependency closure: %v\n%s", err, output)
	}
	dockerfile := strings.ReplaceAll(readDeploymentFile(t, "..", "Dockerfile"), "\r\n", "\n")
	ignore := strings.ReplaceAll(readDeploymentFile(t, "..", ".dockerignore"), "\r\n", "\n")
	imports := strings.Fields(string(output))
	if missing := missingContainerRoots(dockerfile, ignore, imports); len(missing) != 0 {
		t.Fatalf("production dependencies omitted from Docker COPY/context: %v", missing)
	}
	for _, root := range []string{"minerrpc", "queryevents", "updater"} {
		withoutAllow := strings.ReplaceAll(ignore, "!"+root+"/**", "")
		if missing := missingContainerRoots(dockerfile, withoutAllow, imports); len(missing) != 1 || missing[0] != root {
			t.Fatalf("negative control failed to detect missing %s context: %v", root, missing)
		}
	}
}

func TestContainerIncludesReviewedExplorerSharedFiles(t *testing.T) {
	dockerfile := readDeploymentFile(t, "..", "Dockerfile")
	ignore := readDeploymentFile(t, "..", ".dockerignore")
	for _, path := range []string{
		"shared/assetMetadata.mjs", "shared/assetMetadata.d.mts",
		"shared/top200TokenIcons.mjs", "shared/top200TokenIcons.d.mts",
		"shared/top200TokenIcons.snapshot.json", "shared/tokenMetadataUriCases.json",
		"shared/assets/top200-token-icons/*.png",
		"shared/assets/top200-token-icons/TRUSTWALLET-LICENSE",
	} {
		if !strings.Contains(dockerfile, path) || !strings.Contains(ignore, "!"+path) {
			t.Errorf("shared dependency missing from Docker COPY/context: %s", path)
		}
	}
	for _, forbidden := range []string{"!shared/**", "!shared/*", "COPY shared ./", "COPY shared /src/shared"} {
		for _, line := range strings.Split(ignore+"\n"+dockerfile, "\n") {
			if strings.TrimSpace(line) == forbidden {
				t.Errorf("shared inventory admits unreviewed files: %s", forbidden)
			}
		}
	}
}
