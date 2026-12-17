package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"cloud.google.com/go/pubsub" //nolint:staticcheck // TODO: migrate to cloud.google.com/go/pubsub/v2

	indexerdomain "github.com/osmosis-labs/osmosis/v32/ingest/indexer/domain"
)

type pubSubClientState struct {
	mu           sync.Mutex
	pubsubClient *pubsub.Client
	topics       map[string]*pubsub.Topic
}

// PubSubClient is a client for publishing messages to a PubSub topic.
type PubSubClient struct {
	maxPublishDelay          int
	projectId                string
	blockTopicId             string
	transactionTopicId       string
	poolTopicId              string
	tokenSupplyTopicId       string
	tokenSupplyOffsetTopicId string
	pairTopicId              string

	state *pubSubClientState
}

// NewPubSubCLient creates a new PubSubClient.
func NewPubSubCLient(maxPublishDelay int, projectId, blockTopicId, transactionTopicId, poolTopicId, tokenSupplyTopicId, tokenSupplyOffsetTopicId, pairTopicID string) *PubSubClient {
	return &PubSubClient{
		maxPublishDelay:          maxPublishDelay,
		projectId:                projectId,
		blockTopicId:             blockTopicId,
		transactionTopicId:       transactionTopicId,
		poolTopicId:              poolTopicId,
		tokenSupplyTopicId:       tokenSupplyTopicId,
		tokenSupplyOffsetTopicId: tokenSupplyOffsetTopicId,
		pairTopicId:              pairTopicID,
		state: &pubSubClientState{
			topics: make(map[string]*pubsub.Topic),
		},
	}
}

func (p *PubSubClient) getOrCreateTopic(ctx context.Context, topicId string) (*pubsub.Topic, error) {
	if p.state == nil {
		p.state = &pubSubClientState{
			topics: make(map[string]*pubsub.Topic),
		}
	}
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	if p.state.pubsubClient == nil {
		client, err := pubsub.NewClient(ctx, p.projectId)
		if err != nil {
			return nil, err
		}
		p.state.pubsubClient = client
	}

	if p.state.topics == nil {
		p.state.topics = make(map[string]*pubsub.Topic)
	}

	topic, ok := p.state.topics[topicId]
	if !ok {
		// When the message publishing rate is very low, messages may remain pending and stale within the Pub/Sub SDK.
		// To mitigate this, reduce DelayThreshold to ensure timely delivery while reusing the topic for batching.
		topic = p.state.pubsubClient.Topic(topicId)
		topic.PublishSettings.DelayThreshold = time.Duration(p.maxPublishDelay) * time.Second
		p.state.topics[topicId] = topic
	}

	return topic, nil
}

// Close stops all cached PubSub topics and closes the underlying PubSub client.
func (p *PubSubClient) Close() error {
	if p.state == nil {
		return nil
	}
	p.state.mu.Lock()
	defer p.state.mu.Unlock()

	for topicId, topic := range p.state.topics {
		topic.Stop()
		delete(p.state.topics, topicId)
	}

	if p.state.pubsubClient != nil {
		err := p.state.pubsubClient.Close()
		p.state.pubsubClient = nil
		return err
	}
	return nil
}

// publish publishes a message to the PubSub topic.
func (p *PubSubClient) publish(ctx context.Context, message any, topicId string) error {
	topic, err := p.getOrCreateTopic(ctx, topicId)
	if err != nil {
		return err
	}

	// Marshal message to bytes
	msgBytes, err := p.marshal(message)
	if err != nil {
		return err
	}

	result := topic.Publish(ctx, &pubsub.Message{
		Data: msgBytes,
	})

	// Scheduling failures (e.g. pubsub.ErrOverflow when the shared topic buffer is full, or
	// pubsub.ErrTopicStopped after Close) are set on the result before Publish returns.
	// Surface them without blocking on the server ack so batching is preserved.
	select {
	case <-result.Ready():
		if _, err := result.Get(ctx); err != nil {
			return err
		}
	default:
	}

	return nil
}

// Publish implements PubSubClient.PublishBlock
func (p *PubSubClient) PublishBlock(ctx context.Context, block indexerdomain.Block) error {
	// Check if project id and topic id are set
	if p.projectId == "" || p.blockTopicId == "" {
		return errors.New("project id and block topic id must be set")
	}
	block.IngestedAt = time.Now().UTC()
	return p.publish(ctx, block, p.blockTopicId)
}

// PublishTransaction implements PubSubClient.PublishTransaction
func (p *PubSubClient) PublishTransaction(ctx context.Context, txn indexerdomain.Transaction) error {
	// Check if project id and topic id are set
	if p.projectId == "" || p.transactionTopicId == "" {
		return errors.New("project id and transaction topic id must be set")
	}
	txn.IngestedAt = time.Now().UTC()
	return p.publish(ctx, txn, p.transactionTopicId)
}

// PublishTokenSupply implements domain.PubSubClient.
func (p *PubSubClient) PublishTokenSupply(ctx context.Context, tokenSupply indexerdomain.TokenSupply) error {
	// Check if project id and topic id are set
	if p.projectId == "" || p.tokenSupplyTopicId == "" {
		return errors.New("project id and token supply topic id must be set")
	}
	tokenSupply.IngestedAt = time.Now().UTC()
	return p.publish(ctx, tokenSupply, p.tokenSupplyTopicId)
}

// PublishTokenSupplyOffset implements domain.PubSubClient.
func (p *PubSubClient) PublishTokenSupplyOffset(ctx context.Context, tokenSupplyOffset indexerdomain.TokenSupplyOffset) error {
	// Check if project id and topic id are set
	if p.projectId == "" || p.tokenSupplyOffsetTopicId == "" {
		return errors.New("project id and token supply offset topic id must be set")
	}
	tokenSupplyOffset.IngestedAt = time.Now().UTC()
	return p.publish(ctx, tokenSupplyOffset, p.tokenSupplyOffsetTopicId)
}

// PublishPair implements PubSubClient.PublishPair
func (p *PubSubClient) PublishPair(ctx context.Context, pair indexerdomain.Pair) error {
	// Check if project id and topic id are set
	if p.projectId == "" || p.pairTopicId == "" {
		return errors.New("project id and pool topic id must be set")
	}

	pair.IngestedAt = time.Now().UTC()
	return p.publish(ctx, pair, p.pairTopicId)
}

// marshal marshals a message to bytes.
func (p *PubSubClient) marshal(message any) ([]byte, error) {
	data, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	return data, nil
}
