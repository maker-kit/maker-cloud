// Package channel defines the transport boundary and the frozen MQTT topic
// contract. The channel moves bytes only; binding and authorization stay in the
// relay/core layer.
package channel

import (
	"errors"
	"fmt"
	"strings"
)

// Channel publishes and subscribes to opaque byte payloads.
type Channel interface {
	Publish(topic string, payload []byte) error
	Subscribe(topic string, handler func(topic string, payload []byte)) error
	Close() error
}

const (
	UpTopicFilter      = "iot/+/up"
	AppSendTopicFilter = "app/+/send"
)

var ErrInvalidTopic = errors.New("channel: invalid topic")

// Ingress identifies the source inferred from an actual authenticated ingress
// topic. It does not carry an upstream user identity.
type Ingress struct {
	Kind string
	ID   string
}

const (
	IngressApp    = "app"
	IngressDevice = "device"
)

func DownTopic(deviceId string) string {
	return fmt.Sprintf("iot/%s/down", deviceId)
}

func UpTopic(deviceId string) string {
	return fmt.Sprintf("iot/%s/up", deviceId)
}

func AppRecvTopic(appId string) string {
	return fmt.Sprintf("app/%s/recv", appId)
}

func AppSendTopic(appID string) string {
	return fmt.Sprintf("app/%s/send", appID)
}

// ParseIngress accepts only the two cloud ingress topics. The actual topic is
// the authority for source identity; clients cannot self-report it.
func ParseIngress(topic string) (Ingress, error) {
	parts := strings.Split(topic, "/")
	if len(parts) != 3 || !validTopicID(parts[1]) {
		return Ingress{}, ErrInvalidTopic
	}
	switch {
	case parts[0] == "app" && parts[2] == "send":
		return Ingress{Kind: IngressApp, ID: parts[1]}, nil
	case parts[0] == "iot" && parts[2] == "up":
		return Ingress{Kind: IngressDevice, ID: parts[1]}, nil
	default:
		return Ingress{}, ErrInvalidTopic
	}
}

// ParseEndpoint accepts all four frozen endpoint topics.
func ParseEndpoint(topic string) (Ingress, string, error) {
	parts := strings.Split(topic, "/")
	if len(parts) != 3 || !validTopicID(parts[1]) {
		return Ingress{}, "", ErrInvalidTopic
	}
	switch {
	case parts[0] == "app" && parts[2] == "send":
		return Ingress{Kind: IngressApp, ID: parts[1]}, "send", nil
	case parts[0] == "app" && parts[2] == "recv":
		return Ingress{Kind: IngressApp, ID: parts[1]}, "recv", nil
	case parts[0] == "iot" && parts[2] == "up":
		return Ingress{Kind: IngressDevice, ID: parts[1]}, "up", nil
	case parts[0] == "iot" && parts[2] == "down":
		return Ingress{Kind: IngressDevice, ID: parts[1]}, "down", nil
	default:
		return Ingress{}, "", ErrInvalidTopic
	}
}

func validTopicID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.', r == '_', r == ':', r == '-':
		default:
			return false
		}
	}
	return true
}
