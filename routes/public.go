package routes

import (
	"shinkyuShotokan/handlers"
	"shinkyuShotokan/middleware"
	"shinkyuShotokan/services/passwordreset"
	"shinkyuShotokan/utils"

	"github.com/gofiber/fiber/v2"
)

func RegisterPublicRoutes(app *fiber.App) {
	mainRoutes := app.Group("/", middleware.AttachUser)

	// Public pages
	mainRoutes.Get("/", handlers.Home)
	mainRoutes.Get("/instructors", handlers.Instructors)
	mainRoutes.Get("/instructors/sensei_sue", handlers.SenseiSue)
	mainRoutes.Get("/history", handlers.History)
	mainRoutes.Get("/events/:id", handlers.Event)
	mainRoutes.Get("/requirements/:rank", handlers.Requirements)
	mainRoutes.Get("/contact-us", handlers.ContactUs)
	mainRoutes.Get("/calendar", handlers.Calendar)
	mainRoutes.Get("/calendar/:id", handlers.CalendarItemView)

	// Classes (dynamic routes from utils.Classes)
	for _, class := range utils.Classes {
		mainRoutes.Get(class.GetUrl, handlers.Classes)
	}

	// Auth pages
	mainRoutes.Get("/login", handlers.LoginGet)
	mainRoutes.Get("/signup", handlers.SignupGet)
	mainRoutes.Post("/login", handlers.LoginPost)
	mainRoutes.Post("/signup", handlers.SignupPost)
	mainRoutes.Get("/forgot-password", handlers.ForgotPasswordGet)

	// Password reset: one module instance wired at startup with the
	// production SMTP mailer (tests swap in passwordreset.MemoryMailer).
	pwReset := passwordreset.New(passwordreset.SMTPMailer{})
	mainRoutes.Post("/forgot-password", handlers.ForgotPasswordPost(pwReset))
	mainRoutes.Get("/reset-password/:token", handlers.ResetPasswordTokenGet(pwReset))
	mainRoutes.Post("/reset-password/:token", handlers.ResetPasswordTokenPost(pwReset))

	// Gear page
	mainRoutes.Get("/gear", handlers.GearPage)
}
