package backup

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	blockSize = 4 << 20
	overhead  = chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	format    = "wzyrm/backup/v1"
)

var (
	keyEncoding  = base32.StdEncoding.WithPadding(base32.NoPadding)
	errKey       = errors.New("check the recovery key and backup location")
	errIntegrity = errors.New("a backup file is damaged or incomplete")
	errMissing   = errors.New("a required file is missing from the backup")
	objectName   = regexp.MustCompile(`^wz1-[0-9a-f]{32}-[0-9a-f]{32}-[pbsi][0-9a-f]{64}$`)
	hexID        = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hashID       = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func NewRecoveryKey() string {
	var key [35]byte
	rand.Read(key[:32])
	sum := sha256.Sum256(key[:32])
	copy(key[32:], sum[:3])
	raw := keyEncoding.EncodeToString(key[:])
	var groups []string
	for i := 0; i < len(raw); i += 7 {
		groups = append(groups, raw[i:i+7])
	}
	return "WZYRM-" + strings.Join(groups, "-")
}

type keys struct {
	aead   cipher.AEAD
	naming []byte
	id     string
}

func parseKey(s string) (*keys, error) {
	if len(s) > 256 {
		return nil, errKey
	}
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	s = strings.ReplaceAll(s, "-", "")
	if len(s) > keyEncoding.EncodedLen(35) {
		s = strings.TrimPrefix(s, "WZYRM")
	}
	key, err := keyEncoding.DecodeString(s)
	if err != nil || len(key) != 35 {
		return nil, errKey
	}
	sum := sha256.Sum256(key[:32])
	if !hmac.Equal(key[32:], sum[:3]) {
		return nil, errKey
	}
	material, err := hkdf.Key(sha256.New, key[:32], nil, format, 64)
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(material[:32])
	if err != nil {
		return nil, err
	}
	k := &keys{aead: aead, naming: material[32:]}
	k.id = k.mac("key")[:32]
	return k, nil
}

func randomID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (k *keys) mac(s string) string {
	h := hmac.New(sha256.New, k.naming)
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))
}

func (k *keys) prefix() string { return "wz1-" + k.id + "-" }

func (k *keys) namespace(library string) string {
	return k.prefix() + k.mac("library/" + library)[:32] + "-"
}

// The full name binds the format, key, library, object kind and identity.
// Ordering and lengths are separately authenticated by the point's inventory.
func (k *keys) seal(name string, data []byte) []byte {
	nonce := make([]byte, k.aead.NonceSize(), len(data)+overhead)
	rand.Read(nonce)
	return k.aead.Seal(nonce, nonce, data, []byte(format+"/"+name))
}

func (k *keys) open(name string, raw []byte) ([]byte, error) {
	if len(raw) < overhead || len(raw) > blockSize+overhead {
		return nil, errIntegrity
	}
	n := k.aead.NonceSize()
	out, err := k.aead.Open(nil, raw[:n], raw[n:], []byte(format+"/"+name))
	if err != nil {
		return nil, errIntegrity
	}
	return out, nil
}
