package server

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/lyonbrown4d/spack/internal/config"
	"github.com/valyala/fasthttp"
)

func TestRequestLogLeavesFileStreamUnread(t *testing.T) {
	var logs bytes.Buffer
	cfg := config.DefaultConfigForTest()
	cfg.HTTP.RequestLogDetail = true
	app := fiber.New()
	requestLogMiddleware(app, slog.New(slog.NewJSONHandler(&logs, nil)), &cfg)
	body := strings.NewReader("streamed")
	app.Get("/", func(c fiber.Ctx) error {
		c.Set(RequestIDHeader, "stream-id")
		c.Set(fiber.HeaderSetCookie, "secret-response")
		return c.SendStream(body, body.Len())
	})
	var ctx fasthttp.RequestCtx
	ctx.Request.SetRequestURI("/")
	ctx.Request.Header.Set(fiber.HeaderAuthorization, "secret-request")
	app.Handler()(&ctx)
	defer ctx.Response.Reset()
	if !ctx.Response.IsBodyStream() || body.Len() != len("streamed") {
		t.Fatal("request logging consumed the stream")
	}
	if !strings.Contains(logs.String(), "stream-id") || !strings.Contains(logs.String(), `"length":8`) ||
		strings.Contains(logs.String(), "secret-") {
		t.Fatalf("unexpected stream log: %s", logs.String())
	}
}
