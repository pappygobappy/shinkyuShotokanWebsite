// Package passwordreset owns the forgot/reset flow behind three calls:
// Request (by email), Validate (is this token still usable?), and Confirm
// (token + new password). Email delivery sits at a seam — the Mailer
// interface — with an SMTP adapter for production and an in-memory adapter
// for tests. Token storage, entropy policy, hashing, and sibling-token
// cleanup are internal details; callers only learn the method names.
package passwordreset

import (
	"fmt"
	"log"
	"strings"
	"time"

	"shinkyuShotokan/models"
	"shinkyuShotokan/queries"
	"shinkyuShotokan/services/password"
	"shinkyuShotokan/utils"
)

// Mailer delivers the reset email. SMTPMailer is the production adapter;
// MemoryMailer is the test adapter. Two adapters make this seam real.
type Mailer interface {
	SendPasswordReset(toEmail, resetURL string) error
}

// Module owns the password reset flow. Construct with New and wire one
// instance at startup (see routes/public.go).
type Module struct {
	mailer Mailer
}

func New(mailer Mailer) *Module {
	return &Module{mailer: mailer}
}

// Request creates a password reset token for the user with this email and
// emails the link. It returns an error only when the email is missing;
// unknown accounts are indistinguishable from known ones so the flow can't
// be used to enumerate users. baseURL is the request's base URL (e.g.
// "https://shinkyu.example.com") used to build the absolute reset link.
func (m *Module) Request(email, baseURL string) *utils.AppError {
	email = strings.TrimSpace(email)
	if email == "" {
		return &utils.AppError{Code: 422, Message: "Email is required"}
	}

	user := queries.GetUserByEmail(email)
	if user.ID == 0 {
		// Behave identically for unknown accounts: no token, no email.
		return nil
	}

	reset, err := queries.CreatePasswordResetToken(user.ID)
	if err != nil {
		log.Printf("Failed to create password reset token for user %d: %v", user.ID, err)
		return nil
	}

	resetURL := fmt.Sprintf("%s/reset-password/%s", baseURL, reset.Token)
	if err := m.mailer.SendPasswordReset(user.Email, resetURL); err != nil {
		log.Printf("Failed to send password reset email for user %d: %v", user.ID, err)
		return nil
	}

	log.Printf("Password reset email sent for user %d", user.ID)
	return nil
}

// Validate reports whether a token can still be used to reset a password.
func (m *Module) Validate(token string) bool {
	_, ok := validToken(token)
	return ok
}

// Confirm sets a new password from a valid token, marks the token used, and
// removes the user's other outstanding tokens. The password change and token
// invalidation commit atomically. All failure modes are reported as
// *utils.AppError with user-facing messages; handlers render them as-is.
func (m *Module) Confirm(token, newPassword, confirmPassword string) *utils.AppError {
	reset, ok := validToken(token)
	if !ok {
		return &utils.AppError{Code: 422, Message: "The password reset link is invalid or has expired."}
	}

	if newPassword != confirmPassword {
		return &utils.AppError{Code: 422, Message: "Passwords don't match"}
	}

	if err := password.Validate(newPassword); err != nil {
		return &utils.AppError{Code: 422, Message: "Password is not strong enough."}
	}

	user := queries.GetUserById(reset.UserID)
	if user.ID == 0 {
		return &utils.AppError{Code: 404, Message: "User not found."}
	}

	hash, err := password.Hash(newPassword)
	if err != nil {
		log.Printf("Failed to hash password for user %d: %v", user.ID, err)
		return &utils.AppError{Code: 500, Message: "Unable to reset password at this time."}
	}

	if err := queries.CompletePasswordReset(user.ID, token, hash); err != nil {
		log.Printf("Failed to complete password reset for user %d: %v", user.ID, err)
		return &utils.AppError{Code: 500, Message: "Unable to reset password at this time."}
	}

	log.Printf("Password successfully reset for user %d", user.ID)
	return nil
}

// validToken looks up a token and reports whether it is still usable.
func validToken(token string) (models.PasswordResetToken, bool) {
	if token == "" {
		return models.PasswordResetToken{}, false
	}
	reset := queries.GetPasswordResetToken(token)
	if reset.ID == 0 || reset.UsedAt != nil || reset.ExpiresAt.Before(time.Now()) {
		return models.PasswordResetToken{}, false
	}
	return reset, true
}
