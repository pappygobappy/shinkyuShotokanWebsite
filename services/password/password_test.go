package password

import (
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestValidateRejectsWeakPasswords(t *testing.T) {
	weak := []string{
		"",
		"password",
		"12345678",
		"karate",
		"D0j@!", // short even with mixed character classes
	}
	for _, pw := range weak {
		if err := Validate(pw); err == nil {
			t.Errorf("Validate(%q) = nil, want error for weak password", pw)
		}
	}
}

func TestValidateAcceptsStrongPasswords(t *testing.T) {
	strong := "Xk9#mQ2vL8@zW4!pR7$tN6&bY3*cD5-"
	if err := Validate(strong); err != nil {
		t.Errorf("Validate(strong password) = %v, want nil", err)
	}
}

func TestHashProducesVerifiableBcryptAtStandardCost(t *testing.T) {
	pw := "Xk9#mQ2vL8@zW4!pR7$tN6&bY3*cD5-"
	hash, err := Hash(pw)
	if err != nil {
		t.Fatalf("Hash returned error: %v", err)
	}

	// The policy's bcrypt cost is part of the module's contract.
	if !strings.HasPrefix(hash, "$2a$10$") && !strings.HasPrefix(hash, "$2b$10$") {
		t.Errorf("hash %q does not encode bcrypt cost 10", hash)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)); err != nil {
		t.Errorf("hash does not verify against the original password: %v", err)
	}
}
