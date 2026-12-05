package queues

import (
	"testing"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/stretchr/testify/assert"

	"github.com/agscheduler/agscheduler/internal/adaptertest"

	"github.com/agscheduler/agscheduler"
)

func TestMqttSharedSubscriptionTopic(t *testing.T) {
	tests := []struct {
		name    string
		prefix  string
		topic   string
		want    string
		wantErr string
	}{
		{
			name:   "default group",
			prefix: MQTT_TOPIC_PREFIX,
			topic:  "jobs",
			want:   "$share/agscheduler/jobs",
		},
		{
			name:   "custom group",
			prefix: "$share/workers/",
			topic:  "tenant-a/jobs",
			want:   "$share/workers/tenant-a/jobs",
		},
		{
			name:   "group without trailing slash",
			prefix: "$share/workers",
			topic:  "jobs",
			want:   "$share/workers/jobs",
		},
		{
			name:    "ordinary topic prefix",
			prefix:  "tenant-a/",
			topic:   "jobs",
			wantErr: "must use shared subscription format",
		},
		{
			name:    "missing group",
			prefix:  "$share/",
			topic:   "jobs",
			wantErr: "must have the form",
		},
		{
			name:    "missing topic filter",
			prefix:  "$share/workers",
			topic:   "",
			wantErr: "must have the form",
		},
		{
			name:    "wildcard group",
			prefix:  "$share/work+ers/",
			topic:   "jobs",
			wantErr: "contains invalid wildcard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mqttSharedSubscriptionTopic(tt.prefix, tt.topic)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMqttQueue(t *testing.T) {
	opts := mqtt.NewClientOptions().AddBroker("tcp://127.0.0.1:1883")
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.Wait()
	assert.NoError(t, token.Error())
	defer c.Disconnect(250)

	mq := &MqttQueue{
		Cli:         c,
		TopicPrefix: MQTT_TOPIC_PREFIX,
		Topic:       "test_topic",
	}
	broker := &agscheduler.Broker{
		Queues: map[string]agscheduler.QueuePkg{
			testQueue: {
				Queue:   mq,
				Workers: 2,
			},
		},
	}

	adaptertest.RunQueue(t, broker)
}

func TestMqttQueueCustomSharedGroup(t *testing.T) {
	opts := mqtt.NewClientOptions().AddBroker("tcp://127.0.0.1:1883")
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.Wait()
	assert.NoError(t, token.Error())
	defer c.Disconnect(250)

	mq := &MqttQueue{
		Cli:         c,
		TopicPrefix: "$share/agscheduler-test/",
		Topic:       "custom/test_topic",
	}
	broker := &agscheduler.Broker{
		Queues: map[string]agscheduler.QueuePkg{
			testQueue: {
				Queue:   mq,
				Workers: 2,
			},
		},
	}

	adaptertest.RunQueue(t, broker)
}

func TestMqttQueueCloseUnsubscribes(t *testing.T) {
	opts := mqtt.NewClientOptions().AddBroker("tcp://127.0.0.1:1883")
	c := mqtt.NewClient(opts)
	token := c.Connect()
	token.Wait()
	assert.NoError(t, token.Error())
	defer c.Disconnect(250)

	queue := &MqttQueue{
		Cli:         c,
		TopicPrefix: "$share/agscheduler-close-test/",
		Topic:       "test_topic",
	}
	assert.NoError(t, queue.Init(t.Context()))
	assert.NotEmpty(t, queue.subscribedTopic)
	assert.NoError(t, queue.Close())
	assert.Empty(t, queue.subscribedTopic)
}
