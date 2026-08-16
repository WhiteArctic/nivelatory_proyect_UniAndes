package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/nats-io/nats.go"
)

type Queue struct {
	Conn            *nats.Conn
	JS              nats.JetStreamContext
	Stream, Subject string
	AckWait         time.Duration
	MaxDeliver      int
}

func Connect(c config.Config) (*Queue, error) {
	nc, err := nats.Connect(c.NATSURL, nats.Name("okf-platform"), nats.Timeout(5*time.Second), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		return nil, err
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, err
	}
	q := &Queue{Conn: nc, JS: js, Stream: c.NATSStream, Subject: c.NATSSubject, AckWait: c.NATSAckWait, MaxDeliver: c.JobMaxAttempts}
	if err = q.Ensure(context.Background()); err != nil {
		nc.Close()
		return nil, err
	}
	return q, nil
}
func (q *Queue) Close() { q.Conn.Drain(); q.Conn.Close() }
func (q *Queue) Ensure(ctx context.Context) error {
	_, err := q.JS.StreamInfo(q.Stream)
	if err == nil {
		return nil
	}
	if err != nats.ErrStreamNotFound {
		return fmt.Errorf("stream info: %w", err)
	}
	_, err = q.JS.AddStream(&nats.StreamConfig{Name: q.Stream, Subjects: []string{q.Subject}, Storage: nats.FileStorage, Retention: nats.WorkQueuePolicy, MaxAge: 7 * 24 * time.Hour, Discard: nats.DiscardOld, Duplicates: 2 * time.Minute})
	if err == nil {
		return nil
	}
	// API and worker may initialize concurrently. The winner creates the stream;
	// the other process treats a now-visible stream as success.
	if _, checkErr := q.JS.StreamInfo(q.Stream); checkErr == nil {
		return nil
	}
	return err
}
func (q *Queue) Publish(ctx context.Context, topic string, payload []byte) error {
	_, err := q.JS.Publish(topic, payload, nats.Context(ctx))
	return err
}
func (q *Queue) EnsureWorkerConsumer() error {
	cfg := &nats.ConsumerConfig{
		Durable:       "workers",
		AckPolicy:     nats.AckExplicitPolicy,
		AckWait:       q.AckWait,
		MaxDeliver:    q.MaxDeliver,
		FilterSubject: q.Subject,
		ReplayPolicy:  nats.ReplayInstantPolicy,
	}
	info, err := q.JS.ConsumerInfo(q.Stream, "workers")
	if err == nil {
		if info.Config.AckWait == cfg.AckWait && info.Config.MaxDeliver == cfg.MaxDeliver && info.Config.FilterSubject == cfg.FilterSubject {
			return nil
		}
		_, err = q.JS.UpdateConsumer(q.Stream, cfg)
		return err
	}
	if err != nats.ErrConsumerNotFound {
		return err
	}
	_, err = q.JS.AddConsumer(q.Stream, cfg)
	return err
}
