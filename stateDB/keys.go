package statedb

import "fmt"

func kState(shard, bizKey string) []byte {
	b := make([]byte, 0, len("v1_sdb_state_")+len(shard)+1+len(bizKey))
	b = append(b, "v1_sdb_state_"...)
	b = append(b, shard...)
	b = append(b, '_')
	b = append(b, bizKey...)
	return b
}

func kStatePrefix(shard string) []byte {
	b := make([]byte, 0, len("v1_sdb_state_")+len(shard)+1)
	b = append(b, "v1_sdb_state_"...)
	b = append(b, shard...)
	b = append(b, '_')
	return b
}

func kMetaLastAppliedHeight() []byte {
	return []byte("v1_sdb_meta_last_applied_height")
}

func kMetaAppliedBlock(height uint64) []byte {
	return []byte(fmt.Sprintf("v1_sdb_meta_applied_block_%020d", height))
}

func kMetaAppliedBlockPrefix() []byte {
	return []byte("v1_sdb_meta_applied_block_")
}

func kCpLatest() []byte {
	return []byte("v1_sdb_cp_latest")
}

func kCpIndex(height uint64) []byte {
	return []byte(fmt.Sprintf("v1_sdb_cp_h_%020d", height))
}
