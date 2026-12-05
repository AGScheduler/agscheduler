package queues

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"runtime/debug"
	"strings"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/agscheduler/agscheduler"
)

const (
	MQTT_TOPIC_PREFIX = "$share/agscheduler/"
	MQTT_TOPIC        = "topic"
)

// Queue jobs in MQTT.
// History jobs are not supported.
type MqttQueue struct {
	Cli mqtt.Client
	// Shared subscription prefix in the form `$share/<group>/`.
	TopicPrefix string
	// Topic filter after the shared subscription group.
	// It is also used as the publish Topic.
	Topic string

	size int
	jobC chan agscheduler.QueueMessage
	ctx  context.Context

	subscribedTopic string
}

func (q *MqttQueue) Name() string {
	return "MQTT"
}

func (q *MqttQueue) Init(ctx context.Context) error {
	if q.TopicPrefix == "" {
		q.TopicPrefix = MQTT_TOPIC_PREFIX
	}
	if q.Topic == "" {
		q.Topic = MQTT_TOPIC
	}

	q.size = int(math.Abs(float64(q.size)))
	q.ctx = ctx
	q.jobC = make(chan agscheduler.QueueMessage, q.size)

	topic, err := mqttSharedSubscriptionTopic(q.TopicPrefix, q.Topic)
	if err != nil {
		return err
	}
	if t := q.Cli.Subscribe(topic, 2, q.handleMessage); t.Wait() && t.Error() != nil {
		return fmt.Errorf("failed to subscribe `%s`: %s", t, t.Error())
	}
	q.subscribedTopic = topic

	return nil
}

func (q *MqttQueue) PushJob(bJ []byte) error {
	if t := q.Cli.Publish(q.Topic, 2, false, bJ); t.Wait() && t.Error() != nil {
		return t.Error()
	}

	return nil
}

func (q *MqttQueue) PullJob() <-chan agscheduler.QueueMessage {
	return q.jobC
}

func (q *MqttQueue) CountJobs() (int, error) {
	return -1, nil
}

func (q *MqttQueue) Clear() error {
	return nil
}

// Close releases the shared subscription without deleting any queued data.
func (q *MqttQueue) Close() error {
	if q.subscribedTopic == "" {
		return nil
	}
	topic := q.subscribedTopic
	q.subscribedTopic = ""
	if t := q.Cli.Unsubscribe(topic); t.Wait() && t.Error() != nil {
		return fmt.Errorf("failed to unsubscribe `%s`: %s", topic, t.Error())
	}
	return nil
}

func mqttSharedSubscriptionTopic(prefix, topic string) (string, error) {
	subscriptionTopic, err := url.JoinPath(prefix, topic)
	if err != nil {
		return "", err
	}

	const sharedPrefix = "$share/"
	if !strings.HasPrefix(subscriptionTopic, sharedPrefix) {
		return "", fmt.Errorf("MQTT TopicPrefix must use shared subscription format `$share/<group>/`")
	}
	group, topicFilter, ok := strings.Cut(strings.TrimPrefix(subscriptionTopic, sharedPrefix), "/")
	if !ok || group == "" || topicFilter == "" {
		return "", fmt.Errorf("MQTT shared subscription must have the form `$share/<group>/<topic filter>`")
	}
	if strings.ContainsAny(group, "+#") {
		return "", fmt.Errorf("MQTT shared subscription group `%s` contains invalid wildcard", group)
	}

	return subscriptionTopic, nil
}

func (q *MqttQueue) handleMessage(c mqtt.Client, msg mqtt.Message) {
	defer func() {
		if err := recover(); err != nil {
			slog.Error(fmt.Sprintf("MqttQueue handle message error: `%s`", err))
			slog.Debug(string(debug.Stack()))
		}
	}()

	body := msg.Payload()
	delivery := agscheduler.QueueMessage{
		Body: body,
		Ack: func() error {
			return nil
		},
		Nack: func() error {
			return q.PushJob(body)
		},
	}
	select {
	case q.jobC <- delivery:
	case <-q.ctx.Done():
	}
}
