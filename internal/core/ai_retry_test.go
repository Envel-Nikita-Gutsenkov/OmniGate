package core

import (
	"errors"
	"testing"
)

func TestAIRetryableErrorClassification(t *testing.T) {
	if aiRetryableError(nil) {
		t.Fatal("nil error must not be retryable")
	}
	for _, err := range []error{
		errors.New("provider returned HTTP status 401: invalid api key"),
		errors.New("status 400: bad request"),
		errors.New("status 403 forbidden"),
		errors.New("status 404 not found"),
		errors.New("invalid_api_key"),
	} {
		if aiRetryableError(err) {
			t.Fatalf("fatal error must not be retried: %v", err)
		}
	}
	for _, err := range []error{
		errors.New("status 429: too many requests"),
		errors.New("status 500: internal error"),
		errors.New("status 503: unavailable"),
		errors.New("dial tcp: connection reset by peer"),
	} {
		if !aiRetryableError(err) {
			t.Fatalf("transient error must be retried: %v", err)
		}
	}
}
