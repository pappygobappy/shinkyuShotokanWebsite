package handlers

import (
	"html/template"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shinkyuShotokan/models"
	"shinkyuShotokan/utils"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/template/html/v2"
)

// newTestEngine mirrors main.go's addEngineFuncs: the html engine parses all
// templates on first render, and several templates call these helpers, so a
// bare engine fails to load. Keep in sync with main.go if helpers change.
func newTestEngine(t *testing.T) *html.Engine {
	t.Helper()

	engine := html.New("../templates", ".html")

	engine.AddFunc("makeMap", func(values ...interface{}) map[string]interface{} {
		makeMap := make(map[string]interface{})
		for i := 0; i < len(values); i += 2 {
			key, ok := values[i].(string)
			if !ok {
				return makeMap
			}
			makeMap[key] = values[i+1]
		}
		return makeMap
	})
	engine.AddFunc("htmlRender", func(s string) template.HTML { return template.HTML(s) })
	engine.AddFunc("gmtRfc5545", func(t time.Time) string {
		return t.In(time.FixedZone("GMT", 0)).Format("20060102T150405Z")
	})
	engine.AddFunc("yahooDateFormat", func(t time.Time) string {
		return t.In(utils.TZ).Format("20060102T150405Z")
	})
	engine.AddFunc("outlookCalInvite", func(event models.Event) string { return "" })
	engine.AddFunc("startTimePSTString", func(t time.Time) string {
		return t.In(utils.TZ).Format("15:04:05")
	})
	engine.AddFunc("formatTimePST", func(t time.Time, format string) string {
		return t.In(utils.TZ).Format(format)
	})
	engine.AddFunc("isToday", func(today time.Time, day time.Time) bool {
		return today.Year() == day.Year() && today.Month() == day.Month() && today.Day() == day.Day()
	})
	engine.AddFunc("minus", func(target int, subtract int) int { return target - subtract })

	return engine
}

// TestHandleHTMXErrorRendersPartial guards the HTMX error path in
// handleHTMXError: it must render templates/partials/error (which references
// the shared icon_alert define) instead of failing on a missing template.
func TestHandleHTMXErrorRendersPartial(t *testing.T) {
	app := fiber.New(fiber.Config{Views: newTestEngine(t)})

	const message = "The password reset link is invalid or has expired."
	app.Get("/boom", func(c *fiber.Ctx) error {
		c.Locals("hxRequest", true)
		return handleHTMXError(c, 422, message)
	})

	req := httptest.NewRequest("GET", "/boom", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 422 {
		t.Errorf("status = %d, want 422", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	if !strings.Contains(string(body), message) {
		t.Errorf("response body missing error message; got: %q", string(body))
	}
	if !strings.Contains(string(body), "alert-error") {
		t.Errorf("response body missing alert markup; got: %q", string(body))
	}
}
