package snmp

import (
	"encoding/hex"
	"testing"
)

// RFC 3414, A.3 and RFC 7860 has none: the others are checked against pysnmp by hand (docs/architecture.md).
func TestLocalKey(t *testing.T) {
	engine, _ := hex.DecodeString("000000000000000000000002")
	for auth, want := range map[string]string{
		"MD5": "526f5eed9fcce26f8964c2930787d82b",
		"SHA": "6695febc9288e36282235fc7151f128497b38f3f",
	} {
		k := Security{User: "x", Auth: auth, AuthPassword: "maplesyrup"}.Keys(engine)
		if got := hex.EncodeToString(k.authKey); got != want {
			t.Errorf("%s: %s", auth, got)
		}
	}
}
