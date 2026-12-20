package vqueue

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/segmentio/kafka-go"
)

type Handler func(ctx context.Context, message Message) error

type Consumer interface {
	Consume(ctx context.Context, handler Handler) error
	Close() error
}

type KafkaConsumer struct {
	reader    *kafka.Reader
	publisher Publisher
	retry     RetryConfig
	dlqTopic  string
	groupID   string
}

func NewConsumer(
	config ConsumerConfig,
	publisher Publisher,
) (*KafkaConsumer, error) {
	if len(config.Brokers) == 0 {
		return nil, errors.New("kafka brokers are required")
	}

	if config.Topic == "" {
		return nil, errors.New("kafka topic is required")
	}

	if config.GroupID == "" {
		return nil, errors.New("kafka group id is required")
	}

	if publisher == nil {
		return nil, errors.New("publisher is required")
	}

	if config.DLQTopic == "" {
		return nil, errors.New("dlq topic is required")
	}

	if config.DLQTopic == config.Topic {
		return nil, errors.New("dlq topic must differ from original topic")
	}

	if config.Retry.MaxRetries < 0 {
		return nil, errors.New("max retries cannot be negative")
	}

	if config.Retry.MaxRetries > 0 {
		if config.Retry.InitialBackoff <= 0 {
			return nil, errors.New("initial backoff must be positive")
		}

		if config.Retry.MaxBackoff < config.Retry.InitialBackoff {
			return nil, errors.New("invalid max backoff")
		}
	}

	readerConfig := kafka.ReaderConfig{
		Brokers:        config.Brokers,
		Topic:          config.Topic,
		GroupID:        config.GroupID,
		MinBytes:       config.MinBytes,
		MaxBytes:       config.MaxBytes,
		MaxWait:        config.MaxWait,
		StartOffset:    kafka.FirstOffset,
		CommitInterval: 0,
	}

	if err := readerConfig.Validate(); err != nil {
		return nil, err
	}

	return &KafkaConsumer{
		reader:    kafka.NewReader(readerConfig),
		publisher: publisher,
		retry:     config.Retry,
		dlqTopic:  config.DLQTopic,
		groupID:   config.GroupID,
	}, nil
}

func mapFromKafkaMessage(message kafka.Message) Message {
	headers := make([]Header, len(message.Headers))

	for i, header := range message.Headers {
		headers[i] = Header{
			Key:   header.Key,
			Value: header.Value,
		}
	}

	return Message{
		Topic:   message.Topic,
		Key:     string(message.Key),
		Value:   message.Value,
		Headers: headers,
	}
}

func (c *KafkaConsumer) Close() error {
	return c.reader.Close()
}

func (c *KafkaConsumer) Consume(
	ctx context.Context,
	handler Handler,
) error {
	if handler == nil {
		return errors.New("handler must not be nil")
	}

	for {
		message, err := c.reader.FetchMessage(ctx)
		if err != nil {
			return fmt.Errorf("fetch message: %w", err)
		}

		msg := mapFromKafkaMessage(message)

		err = executeWithRetry(ctx, c.retry, handler, msg)

		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		if err != nil {
			metadata := DLQMetadata{
				OriginalPartition: message.Partition,
				OriginalOffset:    message.Offset,
				ConsumerGroup:     c.groupID,
				Attempts:          c.retry.MaxRetries + 1,
				Error:             err,
				FailedAt:          time.Now().UTC(),
			}

			if dlqErr := publishToDLQ(
				ctx,
				c.publisher,
				c.dlqTopic,
				msg,
				metadata,
			); dlqErr != nil {
				return fmt.Errorf("publish to dlq: %w", dlqErr)
			}
		}

		if err := c.reader.CommitMessages(ctx, message); err != nil {
			return fmt.Errorf("commit message: %w", err)
		}
	}
}
