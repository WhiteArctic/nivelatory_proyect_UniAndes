package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/domain"
	"github.com/google/uuid"
)

func TestBundleObjectKeyIsUniquePerExecution(t *testing.T) {
	job := domain.Job{ID: uuid.New(), OwnerID: uuid.New()}
	first := bundleObjectKey(job, uuid.New())
	second := bundleObjectKey(job, uuid.New())
	if first == second {
		t.Fatalf("expected unique object keys, got %q", first)
	}
	if !strings.Contains(first, "/attempt-") || !strings.HasSuffix(first, ".zip") {
		t.Fatalf("unexpected object key format: %q", first)
	}
}

func TestBundleInvalidIsPermanent(t *testing.T) {
	err := permanentError("bundle_invalid", errors.New("required log.md is missing"))
	code, permanent := errorPolicy(err)
	if code != "bundle_invalid" {
		t.Fatalf("expected bundle_invalid, got %q", code)
	}
	if !permanent {
		t.Fatal("bundle validation errors must not be retried")
	}
}

func TestRetryDelayUsesExponentialCapAndJitter(t *testing.T) {
	base := 2 * time.Second
	max := 10 * time.Second
	for attempt := 1; attempt <= 8; attempt++ {
		d := retryDelay(base, max, attempt)
		if d <= 0 || d > max {
			t.Fatalf("attempt %d produced invalid retry delay %s", attempt, d)
		}
		if attempt == 1 && (d < time.Second || d > 2*time.Second) {
			t.Fatalf("attempt 1 delay outside equal-jitter range: %s", d)
		}
		if attempt >= 4 && d < max/2 {
			t.Fatalf("capped attempt %d should stay in [%s,%s], got %s", attempt, max/2, max, d)
		}
	}
}
