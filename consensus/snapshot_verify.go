package consensus

import (
	"fmt"

	statedb "dex/stateDB"
	"dex/types"
)

const maxSnapshotManifestShards = 256

func validateSnapshotManifest(resp *types.StateSnapshotShardsResponse, expectedHeight uint64, certStateRoot []byte) error {
	if resp == nil {
		return fmt.Errorf("nil snapshot manifest")
	}
	if resp.Error != "" {
		return fmt.Errorf("snapshot manifest error: %s", resp.Error)
	}
	if resp.SnapshotHeight != expectedHeight {
		return fmt.Errorf("snapshot height mismatch: got=%d want=%d", resp.SnapshotHeight, expectedHeight)
	}
	root, err := snapshotManifestRoot(resp)
	if err != nil {
		return err
	}
	if len(certStateRoot) != statedb.StateRootSize {
		return fmt.Errorf("cert stateRoot length mismatch: got=%d want=%d", len(certStateRoot), statedb.StateRootSize)
	}
	if statedb.IsZeroFingerprintBytes(certStateRoot) {
		return fmt.Errorf("cert stateRoot is zero")
	}
	_, _, matched := statedb.CompareFingerprintBytes(root, certStateRoot)
	if !matched {
		return fmt.Errorf("snapshot root mismatch")
	}
	return nil
}

func snapshotManifestRoot(resp *types.StateSnapshotShardsResponse) ([]byte, error) {
	if len(resp.Shards) == 0 {
		return nil, fmt.Errorf("manifest contains no shards")
	}
	if len(resp.Shards) > maxSnapshotManifestShards {
		return nil, fmt.Errorf("manifest shard count %d exceeds limit %d", len(resp.Shards), maxSnapshotManifestShards)
	}
	seen := make(map[string]struct{}, len(resp.Shards))
	var acc statedb.StateRootAccumulator
	for _, sh := range resp.Shards {
		if sh.Shard == "" {
			return nil, fmt.Errorf("manifest contains empty shard")
		}
		if _, ok := seen[sh.Shard]; ok {
			return nil, fmt.Errorf("manifest contains duplicate shard %q", sh.Shard)
		}
		seen[sh.Shard] = struct{}{}
		if err := acc.AddShardBytes(sh.Count, sh.TotalKeyBytes, sh.TotalValueBytes, sh.LtHash); err != nil {
			return nil, fmt.Errorf("manifest shard %q: %w", sh.Shard, err)
		}
	}
	return acc.RootBytes(), nil
}
