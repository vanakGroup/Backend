package vqueue

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

type mockPublisher struct {
	message Message
	calls   int
	err     error
}

func (m *mockPublisher) Publish(
	ctx context.Context,
	message Message,
) error {
	m.calls++
	m.message = message

	return m.err
}

var _ Publisher = (*mockPublisher)(nil)

func TestPublishToDLQ_Success(t *testing.T) {
	publisher := &mockPublisher{}

	message := Message{
		Topic: "user.registered",
		Key:   "123",
		Value: []byte(`{"user_id":123}`),
		Headers: []Header{
			{
				Key:   "content-type",
				Value: []byte("application/json"),
			},
		},
	}

	failedAt := time.Date(
		2026, 12, 20, 10, 0, 0, 0, time.UTC,
	)

	metadata := DLQMetadata{
		OriginalPartition: 2,
		OriginalOffset:    15,
		ConsumerGroup:     "vanak-notification",
		Attempts:          4,
		Error:             errors.New("connection failed"),
		FailedAt:          failedAt,
	}

	err := publishToDLQ(
		context.Background(),
		publisher,
		"user.registered.dlq",
		message,
		metadata,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if publisher.calls != 1 {
		t.Fatalf(
			"expected 1 publish call, got %d",
			publisher.calls,
		)
	}

	expected := Message{
		Topic: "user.registered.dlq",
		Key:   "123",
		Value: []byte(`{"user_id":123}`),
		Headers: []Header{
			{
				Key:   "content-type",
				Value: []byte("application/json"),
			},
			{
				Key:   "x-original-topic",
				Value: []byte("user.registered"),
			},
			{
				Key:   "x-original-partition",
				Value: []byte("2"),
			},
			{
				Key:   "x-original-offset",
				Value: []byte("15"),
			},
			{
				Key:   "x-consumer-group",
				Value: []byte("vanak-notification"),
			},
			{
				Key:   "x-attempts",
				Value: []byte("4"),
			},
			{
				Key:   "x-error",
				Value: []byte("connection failed"),
			},
			{
				Key:   "x-failed-at",
				Value: []byte("2026-12-20T10:00:00Z"),
			},
		},
	}

	if !reflect.DeepEqual(publisher.message, expected) {
		t.Errorf(
			"expected message %+v, got %+v",
			expected,
			publisher.message,
		)
	}
}

func TestPublishToDLQ_PublisherError(t *testing.T) {
	expectedErr := errors.New("kafka unavailable")

	publisher := &mockPublisher{
		err: expectedErr,
	}

	message := Message{
		Topic: "user.registered",
		Key:   "123",
		Value: []byte("test message"),
	}

	metadata := DLQMetadata{
		Attempts: 4,
		Error:    errors.New("handler failed"),
		FailedAt: time.Now(),
	}

	err := publishToDLQ(
		context.Background(),
		publisher,
		"user.registered.dlq",
		message,
		metadata,
	)

	if !errors.Is(err, expectedErr) {
		t.Errorf(
			"expected error %v, got %v",
			expectedErr,
			err,
		)
	}

	if publisher.calls != 1 {
		t.Errorf(
			"expected 1 publish call, got %d",
			publisher.calls,
		)
	}
}

func TestPublishToDLQ_OriginalMessageUnchanged(t *testing.T) {
	publisher := &mockPublisher{}

	headers := make([]Header, 1, 10)

	headers[0] = Header{
		Key:   "content-type",
		Value: []byte("application/json"),
	}

	message := Message{
		Topic:   "user.registered",
		Key:     "123",
		Value:   []byte("original payload"),
		Headers: headers,
	}

	metadata := DLQMetadata{
		Attempts: 4,
		Error:    errors.New("handler failed"),
		FailedAt: time.Now(),
	}

	err := publishToDLQ(
		context.Background(),
		publisher,
		"user.registered.dlq",
		message,
		metadata,
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if message.Topic != "user.registered" {
		t.Error("original topic was modified")
	}

	if message.Key != "123" {
		t.Error("original key was modified")
	}

	if string(message.Value) != "original payload" {
		t.Error("original value was modified")
	}

	if len(message.Headers) != 1 {
		t.Fatal("original headers length was modified")
	}

	if message.Headers[0].Key != "content-type" {
		t.Error("original header was modified")
	}

	if string(message.Headers[0].Value) != "application/json" {
		t.Error("original header value was modified")
	}

	// Verify that headers do not share a backing array.
	if &message.Headers[0] == &publisher.message.Headers[0] {
		t.Error("DLQ headers share the original backing array")
	}

	// Verify that append did not modify the original array.
	extended := message.Headers[:cap(message.Headers)]

	for i := 1; i < len(extended); i++ {
		if extended[i].Key != "" || extended[i].Value != nil {
			t.Errorf("original backing array modified at index %d", i)
		}
	}
}
