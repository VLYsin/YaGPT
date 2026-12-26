package main

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/websocket"
)

// A transport error can embed the entire URL (including a provider API key),
// or an arbitrary WebSocket close reason. Never log its string, even in debug.
func voiceFailureLabel(err error, response *http.Response) string {
	if response != nil && response.StatusCode >= 300 && response.StatusCode <= 599 {
		return "http_" + strconv.Itoa(response.StatusCode)
	}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var timeout net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errGeminiTimeout):
		return "timeout"
	case errors.Is(err, errGeminiNotConfigured), errors.Is(err, errRealtimeNotConfigured):
		return "not_configured"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &cert):
		return "tls_certificate"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	}
	if code := websocket.CloseStatus(err); code >= 1000 && code <= 4999 {
		return "ws_" + strconv.Itoa(int(code))
	}
	return "provider_error"
}

// Only standard provider labels are diagnostic data. Treat every other
// string (including a perfectly printable credential) as private.
func voiceProviderCode(code string) string {
	switch v := strings.ToLower(strings.TrimSpace(code)); v {
	case "invalid_argument", "failed_precondition", "unauthenticated", "permission_denied",
		"resource_exhausted", "deadline_exceeded", "unavailable", "internal", "not_found",
		"rate_limit_exceeded", "rate_limit_error", "insufficient_quota", "invalid_api_key",
		"invalid_request_error", "authentication_error", "server_error", "model_not_found",
		"session_expired", "invalid_value", "invalid_model", "unsupported_country_region_territory":
		return v
	}
	return "unknown"
}
