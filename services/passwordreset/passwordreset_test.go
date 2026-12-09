package passwordreset

import (
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"shinkyuShotokan/initializers"
	"shinkyuShotokan/models"
)

const (
	testEmail      = "student@example.com"
	testBaseURL    = "https://dojo.example.com"
	strongPassword = "Xk9#mQ2vL8@zW4!pR7$tN6&bY3*cD5-"
)

// setupTestDB points the queries package at an in-memory SQLite database.
// SQLite is the local stand-in for Postgres, so the module is exercised
// through its interface with the real query code.
func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-memory database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	// A single connection keeps the in-memory database alive for the test.
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.User{}, &models.PasswordResetToken{}); err != nil {
		t.Fatalf("migrate tables: %v", err)
	}
	previous := initializers.DB
	initializers.DB = db
	t.Cleanup(func() { initializers.DB = previous })
	return db
}

func createUser(t *testing.T, db *gorm.DB, email string) models.User {
	t.Helper()
	user := models.User{
		Email:        email,
		PasswordHash: "old-hash",
		FirstName:    "Test",
		LastName:     "Student",
		Type:         models.AdminUser,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return user
}

// requestToken requests a reset for email and returns the token carried by
// the most recent email.
func requestToken(t *testing.T, m *Module, mailer *MemoryMailer, email string) string {
	t.Helper()
	if appErr := m.Request(email, testBaseURL); appErr != nil {
		t.Fatalf("Request(%q) returned error: %s", email, appErr.Message)
	}
	if len(mailer.Sent) == 0 {
		t.Fatalf("Request(%q) did not send an email", email)
	}
	prefix := testBaseURL + "/reset-password/"
	sent := mailer.Sent[len(mailer.Sent)-1]
	if !strings.HasPrefix(sent.ResetURL, prefix) {
		t.Fatalf("reset URL %q does not start with %q", sent.ResetURL, prefix)
	}
	return strings.TrimPrefix(sent.ResetURL, prefix)
}

func TestRequestSendsResetLinkForKnownAccount(t *testing.T) {
	db := setupTestDB(t)
	createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)

	token := requestToken(t, m, mailer, testEmail)

	if got, want := mailer.Sent[0].To, testEmail; got != want {
		t.Errorf("email sent to %q, want %q", got, want)
	}
	if !m.Validate(token) {
		t.Error("token from the email does not validate")
	}
}

func TestRequestStaysSilentForUnknownAccount(t *testing.T) {
	db := setupTestDB(t)
	mailer := &MemoryMailer{}
	m := New(mailer)

	if appErr := m.Request("nobody@example.com", testBaseURL); appErr != nil {
		t.Fatalf("Request for unknown account returned error: %s", appErr.Message)
	}
	if len(mailer.Sent) != 0 {
		t.Errorf("sent %d emails for unknown account, want 0", len(mailer.Sent))
	}
	var tokens []models.PasswordResetToken
	if err := db.Find(&tokens).Error; err != nil {
		t.Fatalf("load tokens: %v", err)
	}
	if len(tokens) != 0 {
		t.Errorf("created %d tokens for unknown account, want 0", len(tokens))
	}
}

func TestRequestRequiresEmail(t *testing.T) {
	setupTestDB(t)
	m := New(&MemoryMailer{})

	appErr := m.Request("   ", testBaseURL)
	if appErr == nil {
		t.Fatal("Request with blank email returned nil error")
	}
	if appErr.Code != 422 {
		t.Errorf("Request with blank email code = %d, want 422", appErr.Code)
	}
}

func TestConfirmChangesPasswordAndConsumesToken(t *testing.T) {
	db := setupTestDB(t)
	user := createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)
	token := requestToken(t, m, mailer, testEmail)

	if appErr := m.Confirm(token, strongPassword, strongPassword); appErr != nil {
		t.Fatalf("Confirm returned error: %s", appErr.Message)
	}

	var updated models.User
	if err := db.First(&updated, user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(updated.PasswordHash), []byte(strongPassword)); err != nil {
		t.Error("stored password hash does not match the new password")
	}
	if m.Validate(token) {
		t.Error("token still validates after Confirm")
	}
	if appErr := m.Confirm(token, strongPassword, strongPassword); appErr == nil {
		t.Error("Confirm accepted a reused token")
	}
}

func TestConfirmRejectsMismatchedPasswords(t *testing.T) {
	db := setupTestDB(t)
	createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)
	token := requestToken(t, m, mailer, testEmail)

	appErr := m.Confirm(token, strongPassword, strongPassword+"x")
	if appErr == nil {
		t.Fatal("Confirm with mismatched passwords returned nil error")
	}
	if appErr.Message != "Passwords don't match" {
		t.Errorf("error = %q, want %q", appErr.Message, "Passwords don't match")
	}
	if !m.Validate(token) {
		t.Error("token was consumed by a failed Confirm")
	}
}

func TestConfirmRejectsWeakPassword(t *testing.T) {
	db := setupTestDB(t)
	createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)
	token := requestToken(t, m, mailer, testEmail)

	if appErr := m.Confirm(token, "password", "password"); appErr == nil {
		t.Fatal("Confirm with weak password returned nil error")
	}
	if !m.Validate(token) {
		t.Error("token was consumed by a failed Confirm")
	}
}

func TestConfirmRejectsExpiredToken(t *testing.T) {
	db := setupTestDB(t)
	createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)
	token := requestToken(t, m, mailer, testEmail)

	if err := db.Model(&models.PasswordResetToken{}).
		Where("token = ?", token).
		Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatalf("expire token: %v", err)
	}

	if appErr := m.Confirm(token, strongPassword, strongPassword); appErr == nil {
		t.Fatal("Confirm accepted an expired token")
	}
}

func TestRequestSupersedesOutstandingTokens(t *testing.T) {
	db := setupTestDB(t)
	createUser(t, db, testEmail)
	mailer := &MemoryMailer{}
	m := New(mailer)

	first := requestToken(t, m, mailer, testEmail)
	second := requestToken(t, m, mailer, testEmail)

	if m.Validate(first) {
		t.Error("first token still validates after a second request")
	}
	if !m.Validate(second) {
		t.Error("second token does not validate")
	}
}
