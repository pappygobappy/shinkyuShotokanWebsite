package handlers

import (
	"fmt"
	"log"
	"os"
	"time"

	"shinkyuShotokan/models"
	"shinkyuShotokan/services/auth"
	"shinkyuShotokan/services/passwordreset"
	"shinkyuShotokan/structs"
	"shinkyuShotokan/utils"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

// SignupGet renders the signup page
func SignupGet(c *fiber.Ctx) error {
	if c.Locals("user") != nil {
		return c.Redirect("/")
	}
	return c.Render("signup", fiber.Map{})
}

// SignupPost handles user registration
func SignupPost(c *fiber.Ctx) error {
	var input auth.SignupInput

	if err := c.BodyParser(&input); err != nil {
		log.Printf("Failed to parse signup request: %v", err)
		return c.Render("signup", fiber.Map{
			"error": "Invalid request body",
		})
	}

	result, appErr := auth.Signup(input)
	if appErr != nil {
		return c.Render("signup", fiber.Map{
			"error": appErr.Message,
		})
	}

	setAuthCookie(c, result.Token, result.ExpiresAt)

	hxRequest := c.Locals("hxRequest") == true
	if hxRequest {
		return c.Redirect("/")
	}

	return c.Redirect("/")
}

// LoginGet renders the login page
func LoginGet(c *fiber.Ctx) error {
	if c.Locals("user") != nil {
		return c.Redirect("/")
	}

	resetMessage := ""
	if c.Query("reset") == "1" {
		resetMessage = "Your password has been reset. Please log in."
	}

	return c.Render("login", fiber.Map{
		"success": resetMessage,
	})
}

// LoginPost handles user authentication
func LoginPost(c *fiber.Ctx) error {
	var input auth.LoginInput

	if err := c.BodyParser(&input); err != nil {
		log.Printf("Failed to parse login request: %v", err)
		return c.Render("login", fiber.Map{
			"error": "Invalid request body",
		})
	}

	result, appErr := auth.Login(input)
	if appErr != nil {
		return c.Render("login", fiber.Map{
			"error": appErr.Message,
		})
	}

	setAuthCookie(c, result.Token, result.ExpiresAt)

	hxRequest := c.Locals("hxRequest") == true
	if hxRequest {
		return c.Redirect("/")
	}

	return c.Redirect("/")
}

// ForgotPasswordGet renders the forgot password page
func ForgotPasswordGet(c *fiber.Ctx) error {
	return c.Render("forgot_password", fiber.Map{})
}

// ForgotPasswordPost handles password reset requests. The passwordreset
// module owns token creation and email delivery; this handler only parses
// the form and renders the result.
func ForgotPasswordPost(pwreset *passwordreset.Module) fiber.Handler {
	return func(c *fiber.Ctx) error {
		var body struct {
			Email string `json:"email"`
		}

		if err := c.BodyParser(&body); err != nil {
			log.Printf("Failed to parse forgot password request: %v", err)
			return c.Render("forgot_password", fiber.Map{
				"error": "Unable to process your request. Please try again.",
			})
		}

		if appErr := pwreset.Request(body.Email, c.BaseURL()); appErr != nil {
			return c.Render("forgot_password", fiber.Map{
				"error": appErr.Message,
			})
		}

		// Same message for known and unknown accounts (prevent enumeration).
		return c.Render("forgot_password", fiber.Map{
			"success": "If an account exists for that email, a password reset link has been sent.",
		})
	}
}

// ResetPasswordTokenGet renders the reset password form when the token is
// still usable.
func ResetPasswordTokenGet(pwreset *passwordreset.Module) fiber.Handler {
	return func(c *fiber.Ctx) error {
		token := c.Params("token")
		if !pwreset.Validate(token) {
			return handleHTMXError(c, 422, "The password reset link is invalid or has expired. Please request a new one.")
		}

		return c.Render("reset_password_token", fiber.Map{
			"token": token,
		})
	}
}

// ResetPasswordTokenPost completes a password reset from a valid token. The
// module owns validation, hashing, and cleanup; this handler only parses the
// form and renders or redirects.
func ResetPasswordTokenPost(pwreset *passwordreset.Module) fiber.Handler {
	return func(c *fiber.Ctx) error {
		token := c.Params("token")

		var body struct {
			NewPassword        string `json:"new_password"`
			ConfirmNewPassword string `json:"confirm_new_password"`
		}

		if err := c.BodyParser(&body); err != nil {
			log.Printf("Failed to parse password reset request: %v", err)
			return handleHTMXError(c, 422, "Unable to process your request. Please try again.")
		}

		if appErr := pwreset.Confirm(token, body.NewPassword, body.ConfirmNewPassword); appErr != nil {
			return c.Render("reset_password_token", fiber.Map{
				"token": token,
				"error": appErr.Message,
			})
		}

		return c.Redirect("/login?reset=1")
	}
}

// LogoutPost handles user logout by clearing the auth cookie
func LogoutPost(c *fiber.Ctx) error {
	u := c.Locals("user")
	user, ok := u.(models.User)

	if !ok || user.ID == 0 {
		log.Println("Invalid user session during logout")
		return c.Redirect("/")
	}

	expiredToken, _ := generateExpiredCookie(user.ID)
	setAuthCookie(c, expiredToken, -1) // -1 = immediately expire

	c.Set("HX-Redirect", "/")
	return c.Next()
}

// AdminUserProfilePage renders the admin user profile page
func AdminUserProfilePage(c *fiber.Ctx) error {
	return c.Render("adminPage", fiber.Map{
		"Page": structs.Page{PageName: "User Profile", Tabs: utils.CurrentTabs(), Classes: utils.Classes},
		"user": c.Locals("user"),
	})
}

// GetUserProfilePageEdit renders the user profile edit page
func GetUserProfilePageEdit(c *fiber.Ctx) error {
	return c.Render("userProfile_edit", fiber.Map{})
}

// Helper functions

func setAuthCookie(c *fiber.Ctx, token string, maxAge int) {
	c.Cookie(&fiber.Cookie{
		Name:     "Authorization",
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HTTPOnly: true,
	})
}

func handleHTMXError(c *fiber.Ctx, code int, message string) error {
	hxRequest := c.Locals("hxRequest") == true

	if hxRequest {
		return c.Status(code).Render("partials/error", fiber.Map{
			"error": message,
		})
	}

	return c.Status(code).JSON(fiber.Map{
		"error": message,
	})
}

func generateExpiredCookie(userID uint) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"exp": time.Now().Add(-(time.Hour * 24 * 30)).Unix(),
		"sub": userID,
	})

	hmacSecret := os.Getenv("HMAC_SECRET")
	if hmacSecret == "" {
		return "", fmt.Errorf("HMAC_SECRET environment variable not set")
	}

	return token.SignedString([]byte(hmacSecret))
}
