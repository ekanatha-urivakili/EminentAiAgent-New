package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// Vault encrypts and decrypts connector secrets at rest using AES-256-GCM.
type Vault struct {
	aead cipher.AEAD
}

// NewVault derives a 256-bit AES-GCM key from the provided master secret bytes.
func NewVault(masterKey []byte) (*Vault, error) {
	if len(masterKey) < 16 {
		return nil, errors.New("master key must be at least 16 bytes")
	}
	sum := sha256.Sum256(masterKey)
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("aes-gcm: %w", err)
	}
	return &Vault{aead: aead}, nil
}

// Encrypt seals plaintext with a fresh random 96-bit nonce and optional associated data (e.g. connector_id:name).
func (v *Vault) Encrypt(plaintext, aad []byte) (nonce, ciphertext []byte, err error) {
	nonce = make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("random nonce: %w", err)
	}
	ciphertext = v.aead.Seal(nil, nonce, plaintext, aad)
	return nonce, ciphertext, nil
}

// Decrypt opens ciphertext using the stored nonce and associated data.
func (v *Vault) Decrypt(nonce, ciphertext, aad []byte) ([]byte, error) {
	if len(nonce) != v.aead.NonceSize() {
		return nil, errors.New("invalid nonce length")
	}
	plain, err := v.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("aes-gcm decrypt failed: %w", err)
	}
	return plain, nil
}
