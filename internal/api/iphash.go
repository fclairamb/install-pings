package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// ipHash is hex(HMAC-SHA256(secret, day + "|" + ip)). The day salts the hash,
// so it cannot link an address from one day to the next.
func ipHash(secret []byte, day, ip string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(day + "|" + ip))

	return hex.EncodeToString(mac.Sum(nil))
}
