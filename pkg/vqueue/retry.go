package vqueue

import (
	"context"
	"time"
)

func executeWithRetry(
	ctx context.Context,
	config RetryConfig,
	handler Handler,
	message Message,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	err := handler(ctx, message)
	if err == nil {
		return nil
	}

	delay := config.InitialBackoff

	for i := 0; i < config.MaxRetries; i++ {

		if waitErr := waitWithContext(ctx, delay); waitErr != nil {
			return waitErr
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		err = handler(ctx, message)
		if err == nil {
			return nil
		}

		if delay > config.MaxBackoff/2 {
			delay = config.MaxBackoff
		} else {
			delay *= 2
		}
	}

	return err
}

func waitWithContext(
	ctx context.Context,
	delay time.Duration,
) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()

	case <-timer.C:
		return nil
	}
}
