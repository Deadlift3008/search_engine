// Package queue publishes and consumes crawl URLs through Kafka.
package queue

import (
	"context"
	"fmt"
	"strings"

	"github.com/segmentio/kafka-go"
)

// Kafka is a URL queue. Messages contain only the URL.
type Kafka struct {
	brokers []string
	writer  *kafka.Writer
}

// New returns a publisher for the given comma-separated brokers.
func New(brokers string) (*Kafka, error) {
	list := splitBrokers(brokers)
	if len(list) == 0 {
		return nil, fmt.Errorf("KAFKA_BROKERS is empty")
	}
	return &Kafka{
		brokers: list,
		writer: &kafka.Writer{
			Addr:                   kafka.TCP(list...),
			Balancer:               &kafka.LeastBytes{},
			RequiredAcks:           kafka.RequireOne,
			AllowAutoTopicCreation: true,
		},
	}, nil
}

// Close flushes the writer.
func (k *Kafka) Close() error {
	return k.writer.Close()
}

// Publish sends rawURL to topic.
func (k *Kafka) Publish(ctx context.Context, topic, rawURL string) error {
	return k.writer.WriteMessages(ctx, kafka.Message{
		Topic: topic,
		Value: []byte(rawURL),
	})
}

// Consume reads topic as a member of group and commits a message only after handle succeeds.
// A cancelled ctx stops the loop without an error.
func (k *Kafka) Consume(ctx context.Context, topic, group string, handle func(context.Context, string) error) error {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: k.brokers,
		Topic:   topic,
		GroupID: group,
	})
	defer func() { _ = reader.Close() }()

	for {
		message, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err := handle(ctx, string(message.Value)); err != nil {
			return err
		}
		if err := reader.CommitMessages(ctx, message); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

func splitBrokers(raw string) []string {
	var brokers []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			brokers = append(brokers, part)
		}
	}
	return brokers
}
