package vqueue

import (
	"context"
	"errors"

	"github.com/segmentio/kafka-go"
)

type Publisher interface {
	Publish(ctx context.Context, message Message) error
}

type Producer interface {
	Publisher
	Close() error
}

type KafkaProducer struct {
	writer *kafka.Writer
}

func NewProducer(config ProducerConfig) (*KafkaProducer, error) {
	if len(config.Brokers) == 0 {
		return nil, errors.New("kafka brokers are required")
	}

	writer := &kafka.Writer{
		Addr:         kafka.TCP(config.Brokers...),
		Balancer:     &kafka.Hash{},
		RequiredAcks: kafka.RequireAll,
		MaxAttempts:  config.MaxAttempts,
		BatchSize:    config.BatchSize,
		BatchTimeout: config.BatchTimeout,
		Async:        false,
	}

	return &KafkaProducer{
		writer: writer,
	}, nil
}

func (p *KafkaProducer) Publish(
	ctx context.Context,
	message Message,
) error {
	if message.Topic == "" {
		return errors.New("kafka topic is required")
	}

	return p.writer.WriteMessages(ctx, kafka.Message{
		Topic:   message.Topic,
		Key:     []byte(message.Key),
		Value:   message.Value,
		Headers: p.mapToHeader(message.Headers),
	})
}

func (p *KafkaProducer) Close() error {
	return p.writer.Close()
}

func (p *KafkaProducer) mapToHeader(headers []Header) []kafka.Header {
	listHeader := make([]kafka.Header, 0, len(headers))
	for _, header := range headers {
		listHeader = append(listHeader, kafka.Header{
			Key:   header.Key,
			Value: header.Value,
		})
	}
	return listHeader
}
