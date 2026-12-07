package guardian

                                                                            
                                                                            
                                                                           
func PublicKeys(keys KeyFile) (btc, account []byte, err error) {
	return publicKeys(keys)
}

                                                                                                                              
func AccountSecp256k1PublicKey(keys KeyFile) ([]byte, error) {
	btc, _, err := publicKeys(keys)
	if err != nil {
		return nil, err
	}
	return accountSecp256k1PublicKey(keys, btc)
}
