package crypto

import "testing"

func TestVault_EncryptDecryptAndAADBinding(t *testing.T) {
	v, err := NewVault([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewVault failed: %v", err)
	}

	aad := []byte("connector-1:github_token")
	nonce, ct, err := v.Encrypt([]byte("ghp_secret_value"), aad)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	plain, err := v.Decrypt(nonce, ct, aad)
	if err != nil || string(plain) != "ghp_secret_value" {
		t.Fatalf("Decrypt mismatch: %q, err=%v", plain, err)
	}

	// Wrong AAD must fail authentication tag verification.
	if _, err := v.Decrypt(nonce, ct, []byte("connector-2:github_token")); err == nil {
		t.Fatal("expected decryption failure with mismatched AAD")
	}
}
