package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestEncryptAndVAPIDRoundTrip(t *testing.T) {
	keys, err := GenerateVAPIDKeys()
	if err != nil {
		t.Fatalf("GenerateVAPIDKeys: %v", err)
	}

	// Simulate browser subscriber keypair + 16-byte auth secret
	uaPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen ua key: %v", err)
	}
	authSecret := make([]byte, 16)
	_, _ = rand.Read(authSecret)

	sub := Subscription{
		Endpoint: "https://web.push.apple.com/QTEST123",
		P256DH:   base64.RawURLEncoding.EncodeToString(uaPriv.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(authSecret),
	}

	want := []byte(`{"title":"Baton","body":"DSH 请求工具授权"}`)
	encrypted, err := EncryptPayload(sub, want)
	if err != nil {
		t.Fatalf("EncryptPayload: %v", err)
	}

	// Decrypt as the User Agent per RFC 8291 / RFC 8188
	salt := encrypted[0:16]
	rs := binary.BigEndian.Uint32(encrypted[16:20])
	if rs != 4096 {
		t.Fatalf("unexpected record size %d", rs)
	}
	idLen := int(encrypted[20])
	if idLen != 65 {
		t.Fatalf("unexpected idLen %d", idLen)
	}
	asPubBytes := encrypted[21 : 21+idLen]
	ciphertext := encrypted[21+idLen:]

	asPub, err := ecdh.P256().NewPublicKey(asPubBytes)
	if err != nil {
		t.Fatalf("parse asPub: %v", err)
	}
	shared, err := uaPriv.ECDH(asPub)
	if err != nil {
		t.Fatalf("ua ECDH: %v", err)
	}

	keyInfo := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, asPubBytes...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		t.Fatalf("hkdf ikm: %v", err)
	}
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)

	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("decrypt failed: %v", err)
	}
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatalf("missing RFC 8188 delimiter")
	}
	got := plain[:len(plain)-1]
	if !bytes.Equal(got, want) {
		t.Fatalf("plaintext mismatch: got %q want %q", got, want)
	}

	// Verify VAPID JWT signature with public key
	hdr, err := SignVAPIDHeader(sub.Endpoint, "mailto:baton@localhost", keys, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("SignVAPIDHeader: %v", err)
	}
	if !strings.HasPrefix(hdr, "vapid t=") || !strings.Contains(hdr, ", k="+keys.PublicKey) {
		t.Fatalf("unexpected header: %s", hdr)
	}
	jwtPart := strings.TrimPrefix(strings.Split(hdr, ", ")[0], "vapid t=")
	parts := strings.Split(jwtPart, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT parts, got %d", len(parts))
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) != 64 {
		t.Fatalf("invalid JWT signature bytes")
	}
	pubBytes, _ := base64.RawURLEncoding.DecodeString(keys.PublicKey)
	pub := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(pubBytes[1:33]),
		Y:     new(big.Int).SetBytes(pubBytes[33:65]),
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r := new(big.Int).SetBytes(sigBytes[0:32])
	s := new(big.Int).SetBytes(sigBytes[32:64])
	if !ecdsa.Verify(pub, sum[:], r, s) {
		t.Fatalf("VAPID ES256 signature verification failed")
	}
}
