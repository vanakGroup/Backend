package vqueue

import (
	"context"
	"strconv"
	"time"
)

type DLQMetadata struct {
	OriginalPartition int
	OriginalOffset    int64
	ConsumerGroup     string
	Attempts          int
	Error             error
	FailedAt          time.Time
}

func publishToDLQ(
	ctx context.Context,
	publisher Publisher,
	dlqTopic string,
	message Message,
	metadata DLQMetadata,
) error {
	headers := make([]Header, len(message.Headers), len(message.Headers)+7)
	copy(headers, message.Headers)

	headers = append(headers,
		Header{
			Key:   "x-original-topic",
			Value: []byte(message.Topic),
		},
		Header{
			Key:   "x-original-partition",
			Value: []byte(strconv.Itoa(metadata.OriginalPartition)),
		},
		Header{
			Key:   "x-original-offset",
			Value: []byte(strconv.FormatInt(metadata.OriginalOffset, 10)),
		},
		Header{
			Key:   "x-consumer-group",
			Value: []byte(metadata.ConsumerGroup),
		},
		Header{
			Key:   "x-attempts",
			Value: []byte(strconv.Itoa(metadata.Attempts)),
		},
		Header{
			Key:   "x-error",
			Value: []byte(metadata.Error.Error()),
		},
		Header{
			Key:   "x-failed-at",
			Value: []byte(metadata.FailedAt.UTC().Format(time.RFC3339Nano)),
		},
	)

	dlqMessage := Message{
		Topic:   dlqTopic,
		Key:     message.Key,
		Value:   message.Value,
		Headers: headers,
	}

	return publisher.Publish(ctx, dlqMessage)
}
