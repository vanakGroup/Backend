package vqueue

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestExecuteWithRetry(t *testing.T) {
	errFirst := errors.New("first attempt failed")
	errSecond := errors.New("second attempt failed")
	errLast := errors.New("last attempt failed")

	tests := []struct {
		name          string
		maxRetries    int
		handlerErrors []error
		expectedCalls int
		expectedError error
	}{
		{
			name:          "initial success",
			maxRetries:    3,
			handlerErrors: []error{nil},
			expectedCalls: 1,
			expectedError: nil,
		},
		{
			name:          "success after first retry",
			maxRetries:    3,
			handlerErrors: []error{errFirst, nil},
			expectedCalls: 2,
			expectedError: nil,
		},
		{
			name:          "success after second retry",
			maxRetries:    3,
			handlerErrors: []error{errFirst, errSecond, nil},
			expectedCalls: 3,
			expectedError: nil,
		},
		{
			name:       "all attempts failed",
			maxRetries: 3,
			handlerErrors: []error{
				errFirst,
				errSecond,
				errSecond,
				errLast,
			},
			expectedCalls: 4,
			expectedError: errLast,
		},
		{
			name:          "zero retries with failure",
			maxRetries:    0,
			handlerErrors: []error{errFirst},
			expectedCalls: 1,
			expectedError: errFirst,
		},
		{
			name:          "zero retries with success",
			maxRetries:    0,
			handlerErrors: []error{nil},
			expectedCalls: 1,
			expectedError: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(
				context.Background(),
				time.Second,
			)
			defer cancel()

			config := RetryConfig{
				MaxRetries:     tt.maxRetries,
				InitialBackoff: time.Millisecond,
				MaxBackoff:     10 * time.Millisecond,
			}

			calls := 0

			handler := func(
				ctx context.Context,
				message Message,
			) error {
				if calls >= len(tt.handlerErrors) {
					t.Fatal("unexpected handler call")
				}

				err := tt.handlerErrors[calls]
				calls++

				return err
			}

			err := executeWithRetry(
				ctx,
				config,
				handler,
				Message{},
			)

			if !errors.Is(err, tt.expectedError) {
				t.Errorf(
					"expected error %v, got %v",
					tt.expectedError,
					err,
				)
			}

			if calls != tt.expectedCalls {
				t.Errorf(
					"expected %d calls, got %d",
					tt.expectedCalls,
					calls,
				)
			}
		})
	}
}

func TestExecuteWithRetry_ContextAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	config := RetryConfig{
		MaxRetries:     3,
		InitialBackoff: time.Millisecond,
		MaxBackoff:     10 * time.Millisecond,
	}

	calls := 0

	handler := func(
		ctx context.Context,
		message Message,
	) error {
		calls++
		return nil
	}

	err := executeWithRetry(ctx, config, handler, Message{})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}

	if calls != 0 {
		t.Errorf("expected 0 calls, got %d", calls)
	}
}

func TestExecuteWithRetry_ContextCancelledDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		50*time.Millisecond,
	)
	defer cancel()

	config := RetryConfig{
		MaxRetries:     3,
		InitialBackoff: 5 * time.Second,
		MaxBackoff:     10 * time.Second,
	}

	calls := 0

	handler := func(
		ctx context.Context,
		message Message,
	) error {
		calls++
		return errors.New("handler failed")
	}

	start := time.Now()

	err := executeWithRetry(ctx, config, handler, Message{})

	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected context.DeadlineExceeded, got %v", err)
	}

	if calls != 1 {
		t.Errorf("expected 1 call, got %d", calls)
	}

	if elapsed >= 2*time.Second {
		t.Errorf("retry did not stop promptly: %v", elapsed)
	}
}

func TestExecuteWithRetry_ExponentialBackoff(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(),
		2*time.Second,
	)
	defer cancel()

	config := RetryConfig{
		MaxRetries:     4,
		InitialBackoff: 10 * time.Millisecond,
		MaxBackoff:     30 * time.Millisecond,
	}

	handlerErr := errors.New("handler failed")
	var timestamps []time.Time

	handler := func(
		ctx context.Context,
		message Message,
	) error {
		timestamps = append(timestamps, time.Now())
		return handlerErr
	}

	err := executeWithRetry(ctx, config, handler, Message{})

	if !errors.Is(err, handlerErr) {
		t.Fatalf("expected %v, got %v", handlerErr, err)
	}

	expectedDelays := []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
		30 * time.Millisecond,
	}

	if len(timestamps) != len(expectedDelays)+1 {
		t.Fatalf("unexpected number of attempts: %d", len(timestamps))
	}

	for i, expected := range expectedDelays {
		actual := timestamps[i+1].Sub(timestamps[i])

		if actual < expected {
			t.Errorf(
				"retry %d: expected at least %v, got %v",
				i+1,
				expected,
				actual,
			)
		}

		if actual > expected+15*time.Millisecond {
			t.Errorf(
				"retry %d: expected approximately %v, got %v",
				i+1,
				expected,
				actual,
			)
		}
	}
}
