package handlers

import (
	"bytes"

	"dex/keys"
	"dex/pb"
	"dex/utils"
)

                                                                           
                                                                               
                                                                             
                                                                                  
                                                                                
                                                 
func retiredMinerArchiveIdentity(account *pb.Account, address string, read func(string) ([]byte, error)) bool {
	if account == nil || account.IsMiner || account.Address != address || account.PublicKeys == nil ||
		!utils.IsDexAddress(address) || !utils.IsDexAddress(account.RewardAddress) || read == nil {
		return false
	}
	secp := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX)]
	if len(secp) != 33 || (secp[0] != 2 && secp[0] != 3) {
		return false
	}
	derived, err := utils.AddressFromSecp256k1PubKey(secp)
	if err != nil || derived != address {
		return false
	}
	if bls12381 := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS12381_G2)]; len(bls12381) > 0 {
		if _, err := utils.DecodeCanonicalBLS12381PublicKey(bls12381); err != nil {
			return false
		}
		owner, err := read(keys.KeyMinerBLS12381PublicKeyOwner(bls12381))
		return err == nil && string(owner) == address
	}
	bls := account.PublicKeys.Keys[int32(pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2)]
	point, err := utils.DeserializePublicKey(bls)
	if err != nil {
		return false
	}
	canonical, err := utils.SerializePublicKey(point)
	if err != nil || !bytes.Equal(bls, canonical) {
		return false
	}
	owner, err := read(keys.KeyMinerBLSPublicKeyOwner(bls))
	return err == nil && string(owner) == address
}
