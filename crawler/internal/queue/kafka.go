// Package queue publishes and consumes crawl URLs through Kafka.
package queue

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
)

const (
	topicPartitions = 3
	topicReplicas   = 1
	ensureAttempts  = 20
	ensurePause     = 500 * time.Millisecond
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

// EnsureTopics creates topics when they are missing. An existing topic is left unchanged.
func (k *Kafka) EnsureTopics(ctx context.Context, topics ...string) error {
	var last error
	for attempt := 0; attempt < ensureAttempts; attempt++ {
		last = k.createTopics(ctx, topics)
		if last == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		timer := time.NewTimer(ensurePause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return last
}

func (k *Kafka) createTopics(ctx context.Context, topics []string) (err error) {
	conn, err := kafka.DialContext(ctx, "tcp", k.brokers[0])
	if err != nil {
		return err
	}
	defer func() {
		if cerr := conn.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	controller, err := conn.Controller()
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(controller.Host, strconv.Itoa(controller.Port))
	controllerConn, err := kafka.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := controllerConn.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	configs := make([]kafka.TopicConfig, 0, len(topics))
	for _, topic := range topics {
		configs = append(configs, kafka.TopicConfig{
			Topic:             topic,
			NumPartitions:     topicPartitions,
			ReplicationFactor: topicReplicas,
		})
	}
	return controllerConn.CreateTopics(configs...)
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
		Brokers:               k.brokers,
		Topic:                 topic,
		GroupID:               group,
		WatchPartitionChanges: true,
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
