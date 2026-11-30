package indexdb

import (
	"dex/pb"
	"sort"

	"github.com/cockroachdb/pebble"
)

type transactionReference struct {
	raw       string
	hasDetail bool
}
type transactionReferenceWork struct{ Unique, Seeks, Iterators int }

                                                                               
                                                                           
                                                                            
                                                                               
func (idb *IndexDB) readBlockTransactionReferences(txs []*pb.AnyTx) (map[string]transactionReference, transactionReferenceWork, error) {
	refs := make(map[string]transactionReference, len(txs))
	for _, tx := range txs {
		if tx != nil && tx.GetTxId() != "" {
			refs[tx.GetTxId()] = transactionReference{}
		}
	}
	work := transactionReferenceWork{Unique: len(refs)}
	if len(refs) == 0 {
		return refs, work, nil
	}
	ids := make([]string, 0, len(refs))
	refPrefix := KeyTxDetailRef("")
	for id := range refs {
		if idb.mayHaveIndexKey(refPrefix + id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return refs, work, nil
	}
	sort.Strings(ids)
	lookup := func(prefix string, visit func(string, []byte)) error {
		iter, err := idb.db.NewIter(&pebble.IterOptions{LowerBound: []byte(prefix), UpperBound: prefixUpperBound([]byte(prefix))})
		if err != nil {
			return err
		}
		defer iter.Close()
		work.Iterators++
		for _, id := range ids {
			key := prefix + id
			work.Seeks++
			var raw []byte
			if iter.SeekGE([]byte(key)) && string(iter.Key()) == key {
				raw = iter.Value()
			}
			if err := iter.Error(); err != nil {
				return err
			}
			visit(id, raw)
		}
		return nil
	}
	if err := lookup(refPrefix, func(id string, raw []byte) { refs[id] = transactionReference{raw: string(raw)} }); err != nil {
		return nil, work, err
	}
	                                                                          
	                                                                          
	shared := ids[:0]
	for _, id := range ids {
		if refs[id].raw != "" {
			shared = append(shared, id)
		}
	}
	ids = shared
	if len(ids) > 0 {
		if err := lookup(KeyTxDetail(""), func(id string, raw []byte) { r := refs[id]; r.hasDetail = len(raw) > 0; refs[id] = r }); err != nil {
			return nil, work, err
		}
	}
	return refs, work, nil
}
