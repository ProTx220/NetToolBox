package snmp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"slices"
)

// Security is a user of SNMP v3. Without Auth nothing is signed, without Priv nothing is encrypted.
type Security struct {
	User               string
	Auth, AuthPassword string
	Priv, PrivPassword string
}

type authProto struct {
	name string
	new  func() hash.Hash
	size int // of the signature
}

type privProto struct {
	name   string
	key    int
	reeder bool // how a key that is too short gets longer: Cisco's way
}

var auths = []authProto{{"MD5", md5.New, 12}, {"SHA", sha1.New, 12}, {"SHA-224", sha256.New224, 16}, {"SHA-256", sha256.New, 24},
	{"SHA-384", sha512.New384, 32}, {"SHA-512", sha512.New, 48}}

var privs = []privProto{{"DES", 16, false}, {"AES", 16, false}, {"AES-192", 24, false}, {"AES-256", 32, false},
	{"AES-192 Cisco", 24, true}, {"AES-256 Cisco", 32, true}}

// AuthNames and PrivNames are the protocols to choose from.
func AuthNames() (out []string) {
	for _, a := range auths {
		out = append(out, a.name)
	}
	return out
}

func PrivNames() (out []string) {
	for _, p := range privs {
		out = append(out, p.name)
	}
	return out
}

// Check says what is wrong with the settings.
func (s Security) Check() error {
	switch {
	case s.User == "":
		return errors.New("the user name of SNMP v3 is missing")
	case s.Auth == "" && s.Priv != "":
		return errors.New("SNMP v3 encrypts only what is signed too: choose a signature")
	case s.Auth != "" && !slices.ContainsFunc(auths, func(a authProto) bool { return a.name == s.Auth }):
		return fmt.Errorf("unknown signature %q", s.Auth)
	case s.Priv != "" && !slices.ContainsFunc(privs, func(p privProto) bool { return p.name == s.Priv }):
		return fmt.Errorf("unknown encryption %q", s.Priv)
	case s.Auth != "" && len(s.AuthPassword) < 8, s.Priv != "" && len(s.PrivPassword) < 8:
		return errors.New("passwords of SNMP v3 have at least 8 characters")
	}
	return nil
}

func (s Security) flags() (f byte) {
	if s.Auth != "" {
		f |= FlagAuth
	}
	if s.Priv != "" {
		f |= FlagPriv
	}
	return f
}

// Keys are those of a user on one device.
type Keys struct {
	auth             *authProto
	priv             *privProto
	authKey, privKey []byte
}

// Keys are made of the passwords and the engine id of the device. The settings must be checked.
func (s Security) Keys(engine []byte) *Keys {
	k := &Keys{}
	if s.Auth == "" {
		return k
	}
	k.auth = &auths[slices.IndexFunc(auths, func(a authProto) bool { return a.name == s.Auth })]
	k.authKey = localKey(k.auth.new, []byte(s.AuthPassword), engine)
	if s.Priv == "" {
		return k
	}
	k.priv = &privs[slices.IndexFunc(privs, func(p privProto) bool { return p.name == s.Priv })]
	k.privKey = localKey(k.auth.new, []byte(s.PrivPassword), engine)
	last := k.privKey
	for len(k.privKey) < k.priv.key {
		if k.priv.reeder { // draft-reeder-snmpv3-usm-3desede: the key is the next password
			last = localKey(k.auth.new, last, engine)
			k.privKey = append(k.privKey, last...)
		} else { // draft-blumenthal-aes-usm
			h := k.auth.new()
			h.Write(k.privKey)
			k.privKey = h.Sum(k.privKey)
		}
	}
	k.privKey = k.privKey[:k.priv.key]
	return k
}

// localKey: a megabyte of the password repeated, hashed, and tied to the device (RFC 3414, A.2).
func localKey(alg func() hash.Hash, password, engine []byte) []byte {
	const total = 1 << 20
	h := alg()
	block := slices.Repeat(password, 4096/len(password)+1)
	for left := total; left > 0; left -= len(block) {
		h.Write(block[:min(left, len(block))])
	}
	ku := h.Sum(nil)
	h.Reset()
	h.Write(ku)
	h.Write(engine)
	h.Write(ku)
	return h.Sum(nil)
}

func (k *Keys) sign(b []byte) []byte {
	h := hmac.New(k.auth.new, k.authKey)
	h.Write(b)
	return h.Sum(nil)[:k.auth.size]
}

func equalMAC(a, b []byte) bool { return hmac.Equal(a, b) }

func (k *Keys) aesIV(salt []byte, boots, time int32) []byte {
	iv := binary.BigEndian.AppendUint32(nil, uint32(boots))
	iv = binary.BigEndian.AppendUint32(iv, uint32(time))
	return append(iv, salt...)
}

func (k *Keys) desIV(salt []byte) []byte {
	iv := make([]byte, 8)
	for i := range iv {
		iv[i] = k.privKey[8+i] ^ salt[i]
	}
	return iv
}

func (k *Keys) encrypt(plain []byte, boots, time int32) (sealed, salt []byte, err error) {
	if k == nil || k.priv == nil {
		return nil, nil, errDecrypt
	}
	salt = make([]byte, 8)
	rand.Read(salt)
	if k.priv.name == "DES" {
		binary.BigEndian.PutUint32(salt, uint32(boots))
		c, err := des.NewCipher(k.privKey[:8])
		if err != nil {
			return nil, nil, err
		}
		sealed = append(slices.Clone(plain), make([]byte, (8-len(plain)%8)%8)...)
		cipher.NewCBCEncrypter(c, k.desIV(salt)).CryptBlocks(sealed, sealed)
		return sealed, salt, nil
	}
	c, err := aes.NewCipher(k.privKey)
	if err != nil {
		return nil, nil, err
	}
	sealed = make([]byte, len(plain))
	cipher.NewCFBEncrypter(c, k.aesIV(salt, boots, time)).XORKeyStream(sealed, plain)
	return sealed, salt, nil
}

func (k *Keys) decrypt(sealed, salt []byte, boots, time int32) ([]byte, error) {
	if len(salt) != 8 {
		return nil, errDecrypt
	}
	plain := make([]byte, len(sealed))
	if k.priv.name == "DES" {
		if len(sealed)%8 != 0 {
			return nil, errDecrypt
		}
		c, err := des.NewCipher(k.privKey[:8])
		if err != nil {
			return nil, err
		}
		cipher.NewCBCDecrypter(c, k.desIV(salt)).CryptBlocks(plain, sealed)
		return plain, nil
	}
	c, err := aes.NewCipher(k.privKey)
	if err != nil {
		return nil, err
	}
	cipher.NewCFBDecrypter(c, k.aesIV(salt, boots, time)).XORKeyStream(plain, sealed)
	return plain, nil
}
