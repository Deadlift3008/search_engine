package queue

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

func TestEnsureTopicsCreatesMissingTopics(t *testing.T) {
	brokers := os.Getenv("KAFKA_BROKERS")
	if brokers == "" {
		t.Skip("KAFKA_BROKERS is not set")
	}
	client, err := New(brokers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})

	id := time.Now().UnixNano()
	urlsTopic := fmt.Sprintf("crawl.urls.ensure.%d", id)
	pagesTopic := fmt.Sprintf("crawl.pages.ensure.%d", id)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := client.EnsureTopics(ctx, urlsTopic, pagesTopic); err != nil {
		t.Fatal(err)
	}
	if err := client.EnsureTopics(ctx, urlsTopic, pagesTopic); err != nil {
		t.Fatal(err)
	}

	conn, err := kafka.DialContext(ctx, "tcp", client.brokers[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Errorf("close conn: %v", err)
		}
	})
	partitions, err := conn.ReadPartitions(urlsTopic, pagesTopic)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, partition := range partitions {
		seen[partition.Topic]++
	}
	if seen[urlsTopic] != topicPartitions || seen[pagesTopic] != topicPartitions {
		t.Fatalf("partitions = %v", seen)
	}
}
