package auth

import "testing"

func TestArgon2idHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword("correct-horse-battery-staple", hash) {
		t.Fatal("VerifyPassword rejected valid password")
	}
	if VerifyPassword("wrong-password", hash) {
		t.Fatal("VerifyPassword accepted wrong password")
	}
}

func TestGenerateAndHashToken(t *testing.T) {
	plain, h1, err := GenerateToken()
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}
	h2 := HashToken(plain)
	if string(h1) != string(h2) || len(h1) != 32 {
		t.Fatalf("token hash mismatch: len=%d", len(h1))
	}
}
