// Package password owns the dojo's password policy: one entropy threshold
// and one hashing rule, shared by signup, change-password, and password
// reset flows. Policy is defined here once; callers map Validate's error
// to their own user-facing message.
package password

import (
	passwordValidator "github.com/wagslane/go-password-validator"
	"golang.org/x/crypto/bcrypt"
)

const minEntropyBits float64 = 60
const bcryptCost int = 10

// Validate reports whether the password meets the dojo's entropy policy.
func Validate(pw string) error {
	return passwordValidator.Validate(pw, minEntropyBits)
}

// Hash returns a bcrypt hash of the password using the dojo's standard cost.
func Hash(pw string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}
