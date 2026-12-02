package output

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

type kafka struct {
	name, topic, prefix string
	timeout             time.Duration
	cl                  *kgo.Client
}

// kafkaMessage is the JSON value of one record.
type kafkaMessage struct {
	Server string  `json:"server"`
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Time   int64   `json:"time"`
}

func newKafka(c config.Output) (*kafka, error) {
	cl, err := kgo.NewClient(kgo.SeedBrokers(c.Brokers...), kgo.DefaultProduceTopic(c.Topic))
	if err != nil {
		return nil, fmt.Errorf("kafka %s: %w", c.Name, err)
	}
	return &kafka{name: c.Name, topic: c.Topic, prefix: c.Prefix, timeout: c.Timeout.Duration, cl: cl}, nil
}

func (k *kafka) Name() string { return k.name }
func (k *kafka) Close() error { k.cl.Close(); return nil }

// Write produces one JSON record per metric, keyed by server so one server's
// samples stay ordered within a partition, and waits for the broker's ack.
func (k *kafka) Write(ctx context.Context, ms []metric.Metric) error {
	if len(ms) == 0 {
		return nil
	}
	recs := make([]*kgo.Record, 0, len(ms))
	for _, m := range ms {
		name := m.Name
		if k.prefix != "" {
			name = metric.SanitizePath(k.prefix) + "." + name
		}
		v, err := json.Marshal(kafkaMessage{Server: m.Server, Name: name, Value: m.Value, Time: m.Time.Unix()})
		if err != nil {
			return fmt.Errorf("kafka %s: %w", k.name, err)
		}
		recs = append(recs, &kgo.Record{Key: []byte(m.Server), Value: v})
	}
	ctx, cancel := context.WithTimeout(ctx, k.timeout)
	defer cancel()
	if err := k.cl.ProduceSync(ctx, recs...).FirstErr(); err != nil {
		return fmt.Errorf("kafka %s: %w", k.name, err)
	}
	return nil
}
