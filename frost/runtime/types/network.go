package types

                                                                           
                                                                           
                                                                               
func NetworkChainID(reader any) uint64 {
	if bound, ok := reader.(interface{ NetworkChainID() uint64 }); ok {
		return bound.NetworkChainID()
	}
	return 0
}
