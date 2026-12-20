package vqueue

import (
	"context"
	"testing"
	"time"
)

func TestKafkaProducer_Publish(t *testing.T) {
	producer, err := NewProducer(ProducerConfig{
		ConnectionConfig: ConnectionConfig{
			Brokers: []string{"localhost:9092"},
		},
		MaxAttempts:  3,
		BatchSize:    1,
		BatchTimeout: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := producer.Close(); err != nil {
			t.Error(err)
		}
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer cancel()

	err = producer.Publish(ctx, Message{
		Topic: "user.registered",
		Key:   "1",
		Value: []byte(`{"user_id":1,"email":"test@example.com"}`),
		Headers: []Header{
			{
				Key:   "content-type",
				Value: []byte("application/json"),
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
