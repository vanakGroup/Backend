package vqueue

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

const testKafkaBroker = "localhost:9092"

type failingDLQPublisher struct {
	err error
}

func (p *failingDLQPublisher) Publish(
	ctx context.Context,
	message Message,
) error {
	return p.err
}

type consumerTestCase struct {
	name             string
	topic            string
	dlqTopic         string
	groupID          string
	failures         int32
	expectedAttempts int32
	expectedDLQ      bool
	failDLQ          bool
}

func TestKafkaConsumer_Integration(t *testing.T) {
	setupCtx, cancel := context.WithTimeout(
		context.Background(),
		60*time.Second,
	)
	defer cancel()

	prefix := fmt.Sprintf(
		"vqueue.test.%d",
		time.Now().UnixNano(),
	)

	tests := []consumerTestCase{
		{
			name:             "successful_processing",
			failures:         0,
			expectedAttempts: 1,
		},
		{
			name:             "successful_after_retry",
			failures:         2,
			expectedAttempts: 3,
		},
		{
			name:             "retries_exhausted",
			failures:         4,
			expectedAttempts: 4,
			expectedDLQ:      true,
		},
		{
			name:             "dlq_publish_failed",
			failures:         4,
			expectedAttempts: 4,
			failDLQ:          true,
		},
	}

	// Prepare all topics before running subtests.
	topics := make([]string, 0, len(tests)*2)

	for i := range tests {
		tests[i].topic = prefix + "." + tests[i].name
		tests[i].dlqTopic = tests[i].topic + ".dlq"
		tests[i].groupID = tests[i].topic + ".group"

		topics = append(
			topics,
			tests[i].topic,
			tests[i].dlqTopic,
		)
	}

	createConsumerTestTopics(t, setupCtx, topics...)

	for _, topic := range topics {
		waitForTopicReady(t, setupCtx, topic)
	}

	cancel()

	// Run subtests after all topics are ready.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runConsumerTestCase(t, tt)
		})
	}
}

func runConsumerTestCase(
	t *testing.T,
	tt consumerTestCase,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		60*time.Second,
	)
	defer cancel()

	producer, err := NewProducer(ProducerConfig{
		ConnectionConfig: ConnectionConfig{
			Brokers: []string{testKafkaBroker},
		},
		MaxAttempts:  10,
		BatchSize:    1,
		BatchTimeout: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("create producer: %v", err)
	}

	// Test-specific retry settings.
	producer.writer.WriteBackoffMin = 200 * time.Millisecond
	producer.writer.WriteBackoffMax = 2 * time.Second

	defer producer.Close()

	config := ConsumerConfig{
		ConnectionConfig: ConnectionConfig{
			Brokers: []string{testKafkaBroker},
		},
		Topic:    tt.topic,
		GroupID:  tt.groupID,
		DLQTopic: tt.dlqTopic,
		MinBytes: 1,
		MaxBytes: 1024 * 1024,
		MaxWait:  100 * time.Millisecond,
		Retry: RetryConfig{
			MaxRetries:     3,
			InitialBackoff: 10 * time.Millisecond,
			MaxBackoff:     40 * time.Millisecond,
		},
	}

	dlqErr := errors.New("dlq unavailable")

	var publisher Publisher = producer

	if tt.failDLQ {
		publisher = &failingDLQPublisher{
			err: dlqErr,
		}
	}

	consumer, err := NewConsumer(config, publisher)
	if err != nil {
		t.Fatalf("create consumer: %v", err)
	}

	consumerClosed := false

	defer func() {
		if !consumerClosed {
			consumer.Close()
		}
	}()

	var attempts atomic.Int32

	handlerErr := errors.New("handler failed")

	handler := func(
		ctx context.Context,
		message Message,
	) error {
		attempt := attempts.Add(1)

		if attempt <= tt.failures {
			return handlerErr
		}

		return nil
	}

	original := Message{
		Topic: tt.topic,
		Key:   "123",
		Value: []byte(`{"user_id":123}`),
		Headers: []Header{
			{
				Key:   "content-type",
				Value: []byte("application/json"),
			},
		},
	}

	if err := producer.Publish(ctx, original); err != nil {
		t.Fatalf(
			"publish original message to %s: %v",
			tt.topic,
			err,
		)
	}

	t.Logf("original message published: %s", tt.topic)

	consumeCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()

	done := make(chan error, 1)

	go func() {
		done <- consumer.Consume(consumeCtx, handler)
	}()

	if tt.failDLQ {
		select {
		case err := <-done:
			if !errors.Is(err, dlqErr) {
				t.Fatalf(
					"expected DLQ error, got %v",
					err,
				)
			}

		case <-ctx.Done():
			t.Fatal("consumer did not stop after DLQ failure")
		}
	} else {
		waitForConsumerTestOffset(
			t,
			ctx,
			tt.topic,
			tt.groupID,
			1,
			done,
		)

		stopConsumer()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf(
					"unexpected consumer error: %v",
					err,
				)
			}

		case <-ctx.Done():
			t.Fatal("consumer did not stop")
		}
	}

	if got := attempts.Load(); got != tt.expectedAttempts {
		t.Errorf(
			"expected %d attempts, got %d",
			tt.expectedAttempts,
			got,
		)
	}

	closeErr := consumer.Close()
	consumerClosed = true

	if closeErr != nil {
		t.Fatalf("close consumer: %v", closeErr)
	}

	if tt.expectedDLQ {
		assertConsumerTestDLQ(
			t,
			ctx,
			tt.dlqTopic,
			original,
			tt.groupID,
		)
	} else {
		assertConsumerTestTopicEmpty(
			t,
			ctx,
			tt.dlqTopic,
		)
	}

	if tt.failDLQ {
		assertConsumerTestUncommitted(
			t,
			ctx,
			config,
			producer,
			original,
		)
	}

	t.Logf(
		"handler attempts verified: %d",
		attempts.Load(),
	)
}

// --------------------------------------------------
// Topic Management
// --------------------------------------------------

func createConsumerTestTopics(
	t *testing.T,
	ctx context.Context,
	topics ...string,
) {
	t.Helper()

	conn, err := kafka.DialContext(
		ctx,
		"tcp",
		testKafkaBroker,
	)
	if err != nil {
		t.Fatalf("connect to kafka: %v", err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}

	configs := make([]kafka.TopicConfig, 0, len(topics))

	for _, topic := range topics {
		configs = append(configs, kafka.TopicConfig{
			Topic:             topic,
			NumPartitions:     1,
			ReplicationFactor: 1,
		})
	}

	if err := conn.CreateTopics(configs...); err != nil {
		t.Fatalf("create test topics: %v", err)
	}

	t.Logf("created %d test topics", len(topics))

	// Cleanup runs after all subtests have finished.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			15*time.Second,
		)
		defer cancel()

		conn, err := kafka.DialContext(
			cleanupCtx,
			"tcp",
			testKafkaBroker,
		)
		if err != nil {
			t.Logf("cleanup connection failed: %v", err)
			return
		}
		defer conn.Close()

		if deadline, ok := cleanupCtx.Deadline(); ok {
			conn.SetDeadline(deadline)
		}

		if err := conn.DeleteTopics(topics...); err != nil {
			t.Logf("topic cleanup failed: %v", err)
			return
		}

		t.Logf("deleted %d test topics", len(topics))
	})
}

// --------------------------------------------------
// Topic Readiness
// --------------------------------------------------

func waitForTopicReady(
	t *testing.T,
	ctx context.Context,
	topic string,
) {
	t.Helper()

	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error

	for {
		attemptCtx, cancel := context.WithTimeout(
			ctx,
			2*time.Second,
		)

		conn, err := kafka.DialLeader(
			attemptCtx,
			"tcp",
			testKafkaBroker,
			topic,
			0,
		)

		if err == nil {
			if deadline, ok := attemptCtx.Deadline(); ok {
				conn.SetDeadline(deadline)
			}

			_, _, err = conn.ReadOffsets()

			conn.Close()
		}

		cancel()

		if err == nil {
			t.Logf("topic ready: %s", topic)
			return
		}

		lastErr = err

		select {
		case <-ctx.Done():
			t.Fatalf(
				"topic %s is not ready: %v",
				topic,
				lastErr,
			)

		case <-ticker.C:
		}
	}
}

// --------------------------------------------------
// Offset Verification
// --------------------------------------------------

func waitForConsumerTestOffset(
	t *testing.T,
	ctx context.Context,
	topic string,
	groupID string,
	expectedOffset int64,
	done <-chan error,
) {
	t.Helper()

	client := &kafka.Client{
		Addr: kafka.TCP(testKafkaBroker),
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error

	for {
		requestCtx, cancel := context.WithTimeout(
			ctx,
			2*time.Second,
		)

		response, err := client.OffsetFetch(
			requestCtx,
			&kafka.OffsetFetchRequest{
				GroupID: groupID,
				Topics: map[string][]int{
					topic: {0},
				},
			},
		)

		cancel()

		if err != nil {
			lastErr = err
		} else if response.Error != nil {
			lastErr = response.Error
		} else {
			for _, partition := range response.Topics[topic] {
				if partition.Error != nil {
					lastErr = partition.Error
					continue
				}

				if partition.Partition == 0 &&
					partition.CommittedOffset == expectedOffset {

					t.Logf(
						"offset committed: topic=%s offset=%d",
						topic,
						expectedOffset,
					)

					return
				}
			}
		}

		select {
		case err := <-done:
			t.Fatalf(
				"consumer stopped before committing offset: %v",
				err,
			)

		case <-ctx.Done():
			t.Fatalf(
				"offset %d was not committed: %v, last error: %v",
				expectedOffset,
				ctx.Err(),
				lastErr,
			)

		case <-ticker.C:
		}
	}
}

// --------------------------------------------------
// DLQ Verification
// --------------------------------------------------

func assertConsumerTestDLQ(
	t *testing.T,
	ctx context.Context,
	dlqTopic string,
	original Message,
	groupID string,
) {
	t.Helper()

	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:   []string{testKafkaBroker},
		Topic:     dlqTopic,
		Partition: 0,
		MinBytes:  1,
		MaxBytes:  1024 * 1024,
		MaxWait:   100 * time.Millisecond,
	})
	defer reader.Close()

	if err := reader.SetOffset(kafka.FirstOffset); err != nil {
		t.Fatalf("set DLQ reader offset: %v", err)
	}

	message, err := reader.FetchMessage(ctx)
	if err != nil {
		t.Fatalf("fetch DLQ message: %v", err)
	}

	if string(message.Key) != original.Key {
		t.Errorf(
			"expected DLQ key %q, got %q",
			original.Key,
			string(message.Key),
		)
	}

	if string(message.Value) != string(original.Value) {
		t.Error("DLQ value does not match original value")
	}

	headers := make(map[string]string)

	for _, header := range message.Headers {
		headers[header.Key] = string(header.Value)
	}

	expectedHeaders := map[string]string{
		"content-type":         "application/json",
		"x-original-topic":     original.Topic,
		"x-original-partition": "0",
		"x-original-offset":    "0",
		"x-consumer-group":     groupID,
		"x-attempts":           "4",
		"x-error":              "handler failed",
	}

	for key, expected := range expectedHeaders {
		if headers[key] != expected {
			t.Errorf(
				"header %s: expected %q, got %q",
				key,
				expected,
				headers[key],
			)
		}
	}

	if _, err := time.Parse(
		time.RFC3339Nano,
		headers["x-failed-at"],
	); err != nil {
		t.Errorf("invalid x-failed-at header: %v", err)
	}

	t.Logf("DLQ message verified: %s", dlqTopic)
}

// --------------------------------------------------
// Empty Topic Verification
// --------------------------------------------------

func assertConsumerTestTopicEmpty(
	t *testing.T,
	ctx context.Context,
	topic string,
) {
	t.Helper()

	conn, err := kafka.DialLeader(
		ctx,
		"tcp",
		testKafkaBroker,
		topic,
		0,
	)
	if err != nil {
		t.Fatalf(
			"connect to topic %s: %v",
			topic,
			err,
		)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}

	first, last, err := conn.ReadOffsets()
	if err != nil {
		t.Fatalf(
			"read offsets for topic %s: %v",
			topic,
			err,
		)
	}

	if first != last {
		t.Errorf(
			"expected empty topic %s, found %d messages",
			topic,
			last-first,
		)
	}

	t.Logf("empty topic verified: %s", topic)
}

// --------------------------------------------------
// Uncommitted Message Verification
// --------------------------------------------------

func assertConsumerTestUncommitted(
	t *testing.T,
	ctx context.Context,
	config ConsumerConfig,
	publisher Publisher,
	original Message,
) {
	t.Helper()

	consumer, err := NewConsumer(config, publisher)
	if err != nil {
		t.Fatalf("recreate consumer: %v", err)
	}
	defer consumer.Close()

	message, err := consumer.reader.FetchMessage(ctx)
	if err != nil {
		t.Fatalf(
			"expected uncommitted message to be redelivered: %v",
			err,
		)
	}

	if message.Offset != 0 {
		t.Errorf(
			"expected offset 0, got %d",
			message.Offset,
		)
	}

	if string(message.Key) != original.Key {
		t.Error("redelivered key does not match original key")
	}

	if string(message.Value) != string(original.Value) {
		t.Error("redelivered value does not match original value")
	}

	t.Log("uncommitted message successfully redelivered")
}
