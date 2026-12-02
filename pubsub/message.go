// Package pubsub publishes and consumes messages through one small
// interface, whatever the broker. Adapters live in their own modules:
// weft/pubsub/nats (NATS JetStream, the default) and weft/pubsub/kafka
// (franz-go). Memory is an in-process driver for tests.
//
//	ps := pubsub.New(natsDriver, cfg.PubSub, pubsub.Source(cfg.App.Name))
//	ps.Subscribe("orders.created", "billing", handleOrderCreated)
//	err := ps.Publish(ctx, pubsub.Message{Subject: "orders.created", Data: b})
//
// PubSub is a weft.Server: register it with the App so subscriptions start
// with the service and stop before the broker connection closes.
//
// Delivery is at least once. A handler that returns an error is retried
// with backoff, and after max_deliveries attempts (or at once for a
// Permanent error) the message goes to the dead-letter subject. Message IDs
// let brokers and handlers drop duplicates.
package pubsub

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
)

// CloudEvents headers (binary content mode) that Publish sets when they
// are missing.
const (
	HeaderID          = "ce-id"
	HeaderSource      = "ce-source"
	HeaderType        = "ce-type"
	HeaderSpecVersion = "ce-specversion"
	HeaderTime        = "ce-time"
)

// Dead-letter headers, added to a message published to the dead-letter
// subject.
const (
	HeaderDeadLetterError   = "weft-dlq-error"
	HeaderDeadLetterSubject = "weft-dlq-subject"
	HeaderDeadLetterGroup   = "weft-dlq-group"
)

// Message is one event.
type Message struct {
	// ID identifies the message for deduplication. Publish sets a random
	// one when it is empty; set it yourself (for example from an outbox row
	// or a business key) to make republishing safe.
	ID string
	// Subject is the NATS subject or the Kafka topic.
	Subject string
	// Data is the payload, usually a marshalled proto message.
	Data []byte
	// Header holds string metadata, including the CloudEvents ce-* headers
	// and trace context.
	Header map[string]string
	// Attempt numbers deliveries of a received message from 1. It is zero
	// when publishing.
	Attempt int
}

// NewID returns a random 128-bit hex message ID.
func NewID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return hex.EncodeToString(b[:])
}

// withHeader returns a copy of m whose Header is a new map holding m's
// headers, so callers' maps are never modified.
func (m Message) withHeader() Message {
	h := make(map[string]string, len(m.Header)+6)
	maps.Copy(h, m.Header)
	m.Header = h
	return m
}

// setDefault sets header k to v unless it already has a value.
func (m Message) setDefault(k, v string) {
	if m.Header[k] == "" {
		m.Header[k] = v
	}
}
