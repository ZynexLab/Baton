package push

import (
	"bytes"
	"context"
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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"time"
)

// ErrSubscriptionExpired indicates the push endpoint returned 404 or 410 Gone.
var ErrSubscriptionExpired = errors.New("push subscription expired")

type VAPIDKeys struct {
	PublicKey  string // 65-byte uncompressed P-256 point, base64url (no padding)
	PrivateKey string // 32-byte raw P-256 scalar, base64url (no padding)
}

type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256DH   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type Payload struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	RoomID  string `json:"room_id,omitempty"`
	Tag     string `json:"tag,omitempty"`
	URL     string `json:"url,omitempty"`
	Urgency string `json:"urgency,omitempty"` // very-low | low | normal | high
}

// GenerateVAPIDKeys creates a fresh P-256 VAPID keypair encoded as raw base64url.
func GenerateVAPIDKeys() (VAPIDKeys, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return VAPIDKeys{}, err
	}
	ecdhPriv, err := priv.ECDH()
	if err != nil {
		return VAPIDKeys{}, err
	}
	return VAPIDKeys{
		PrivateKey: base64.RawURLEncoding.EncodeToString(ecdhPriv.Bytes()),
		PublicKey:  base64.RawURLEncoding.EncodeToString(ecdhPriv.PublicKey().Bytes()),
	}, nil
}

func decodeBase64Flexible(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

// EncryptPayload implements RFC 8291 (aes128gcm) Web Push payload encryption using Go stdlib.
func EncryptPayload(sub Subscription, plaintext []byte) ([]byte, error) {
	uaPubBytes, err := decodeBase64Flexible(sub.P256DH)
	if err != nil {
		return nil, fmt.Errorf("decode p256dh: %w", err)
	}
	authSecret, err := decodeBase64Flexible(sub.Auth)
	if err != nil {
		return nil, fmt.Errorf("decode auth: %w", err)
	}
	if len(uaPubBytes) != 65 || uaPubBytes[0] != 0x04 {
		return nil, errors.New("invalid p256dh public key length")
	}
	if len(authSecret) != 16 {
		return nil, errors.New("invalid auth secret length")
	}

	uaPub, err := ecdh.P256().NewPublicKey(uaPubBytes)
	if err != nil {
		return nil, fmt.Errorf("parse p256dh: %w", err)
	}
	asPriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	asPubBytes := asPriv.PublicKey().Bytes()

	ecdhSecret, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}

	// RFC 8291 Section 3.3: IKM = HKDF(salt=auth_secret, IKM=ecdh_secret, info="WebPush: info\0" || ua_public || as_public, L=32)
	keyInfo := make([]byte, 0, len("WebPush: info\x00")+len(uaPubBytes)+len(asPubBytes))
	keyInfo = append(keyInfo, []byte("WebPush: info\x00")...)
	keyInfo = append(keyInfo, uaPubBytes...)
	keyInfo = append(keyInfo, asPubBytes...)

	ikm, err := hkdf.Key(sha256.New, ecdhSecret, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}

	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}

	// CEK (16 bytes) and Nonce (12 bytes) per RFC 8291 Section 3.4
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// RFC 8188 final record delimiter 0x02
	padded := make([]byte, len(plaintext)+1)
	copy(padded, plaintext)
	padded[len(plaintext)] = 0x02

	ciphertext := gcm.Seal(nil, nonce, padded, nil)

	// RFC 8188 aes128gcm header: salt(16) || rs(4) || idlen(1) || keyid(65)
	const recordSize uint32 = 4096
	header := make([]byte, 16+4+1+len(asPubBytes))
	copy(header[0:16], salt)
	binary.BigEndian.PutUint32(header[16:20], recordSize)
	header[20] = byte(len(asPubBytes))
	copy(header[21:], asPubBytes)

	out := make([]byte, 0, len(header)+len(ciphertext))
	out = append(out, header...)
	out = append(out, ciphertext...)
	return out, nil
}

// SignVAPIDHeader generates an RFC 8292 Authorization header ("vapid t=..., k=...").
func SignVAPIDHeader(endpoint, subject string, keys VAPIDKeys, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("invalid push endpoint URL")
	}
	aud := u.Scheme + "://" + u.Host

	privBytes, err := decodeBase64Flexible(keys.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		return "", errors.New("invalid VAPID private key")
	}
	pubBytes, err := decodeBase64Flexible(keys.PublicKey)
	if err != nil || len(pubBytes) != 65 || pubBytes[0] != 0x04 {
		return "", errors.New("invalid VAPID public key")
	}

	privKey := &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(pubBytes[1:33]),
			Y:     new(big.Int).SetBytes(pubBytes[33:65]),
		},
		D: new(big.Int).SetBytes(privBytes),
	}

	if subject == "" {
		subject = "mailto:baton@localhost"
	}
	hdrJSON, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claimsJSON, _ := json.Marshal(map[string]any{
		"aud": aud,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": subject,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)

	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, privKey, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[0:32])
	s.FillBytes(sig[32:64])

	jwt := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	return fmt.Sprintf("vapid t=%s, k=%s", jwt, keys.PublicKey), nil
}

// Send dispatches an encrypted native Web Push message to a browser/PWA push endpoint.
func Send(ctx context.Context, client *http.Client, keys VAPIDKeys, sub Subscription, payload Payload) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	body, err := EncryptPayload(sub, raw)
	if err != nil {
		return err
	}
	authHeader, err := SignVAPIDHeader(sub.Endpoint, "mailto:baton@localhost", keys, time.Now().UTC())
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", "86400")
	urgency := payload.Urgency
	if urgency == "" {
		urgency = "normal"
	}
	req.Header.Set("Urgency", urgency)
	req.Header.Set("Authorization", authHeader)

	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return ErrSubscriptionExpired
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("push endpoint HTTP %d: %s", resp.StatusCode, string(msg))
	}
	return nil
}
