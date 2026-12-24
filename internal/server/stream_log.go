package server

import (
	"log/slog"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	slogfiber "github.com/samber/slog-fiber"
	"go.opentelemetry.io/otel/trace"
)

func logStreamRequest(c fiber.Ctx, logger *slog.Logger, start time.Time, detail bool) {
	end := time.Now()
	request := []slog.Attr{
		slog.Time("time", start.UTC()), slog.String("method", c.Method()),
		slog.String("host", c.Hostname()), slog.String("path", c.Path()),
		slog.String("route", requestRoute(c)), slog.Int("length", c.Request().Header.ContentLength()),
	}
	response := []slog.Attr{
		slog.Time("time", end.UTC()), slog.Duration("latency", end.Sub(start)),
		slog.Int("status", c.Response().StatusCode()), slog.Int("length", c.Response().Header.ContentLength()),
	}
	if detail {
		request = append(request, streamHeaders(c.GetReqHeaders(), slogfiber.HiddenRequestHeaders))
		response = append(response, streamHeaders(c.GetRespHeaders(), slogfiber.HiddenResponseHeaders))
	}
	attrs := []slog.Attr{
		slog.GroupAttrs("request", request...), slog.GroupAttrs("response", response...),
		slog.String("request_id", c.GetRespHeader(RequestIDHeader)),
	}
	if span := trace.SpanContextFromContext(c.Context()); span.IsValid() {
		attrs = append(attrs, slog.String(slogfiber.TraceIDKey, span.TraceID().String()),
			slog.String(slogfiber.SpanIDKey, span.SpanID().String()))
	}
	logger.LogAttrs(c.Context(), slog.LevelInfo, "Incoming request", attrs...)
}

func streamHeaders(headers map[string][]string, hidden map[string]struct{}) slog.Attr {
	fields := make([]slog.Attr, 0, len(headers))
	for name, values := range headers {
		if _, skip := hidden[strings.ToLower(name)]; !skip {
			fields = append(fields, slog.Any(name, values))
		}
	}
	return slog.GroupAttrs("header", fields...)
}
