package passwordreset

// MemoryMailer records sent emails instead of delivering them. It is the
// test adapter for the Mailer seam: construct a Module with it and assert on
// Sent to verify what would have been emailed.
type MemoryMailer struct {
	// Sent holds every email the module asked to deliver, in order.
	Sent []SentEmail
}

// SentEmail is one captured reset email.
type SentEmail struct {
	To       string
	ResetURL string
}

// SendPasswordReset records the email and always succeeds.
func (m *MemoryMailer) SendPasswordReset(toEmail, resetURL string) error {
	m.Sent = append(m.Sent, SentEmail{To: toEmail, ResetURL: resetURL})
	return nil
}
