package vqueue

import "time"

type ConnectionConfig struct {
	Brokers []string
}

type ProducerConfig struct {
	ConnectionConfig

	MaxAttempts  int
	BatchSize    int
	BatchTimeout time.Duration
}

type ConsumerConfig struct {
	ConnectionConfig

	Topic    string
	GroupID  string
	MinBytes int
	MaxBytes int
	MaxWait  time.Duration

	Retry    RetryConfig
	DLQTopic string
}

type RetryConfig struct {
	MaxRetries     int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
}
