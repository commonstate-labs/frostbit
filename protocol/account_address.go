package protocol

                                                                         
                                                                                  
func IsCanonicalAccountAddress(address string) bool {
	if len(address) != 42 || address[:2] != "0x" {
		return false
	}
	for i := 2; i < len(address); i++ {
		digit := address[i]
		if !(digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f') {
			return false
		}
	}
	return true
}
