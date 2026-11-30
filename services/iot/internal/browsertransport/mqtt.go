package browsertransport

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/channel"
)

// Subscription is one authenticated app principal, never a cloud/admin client.
type Subscription interface {
	Frames() <-chan []byte
	Done() <-chan struct{}
	Close()
}

type Broker interface {
	Open(context.Context, string, string) (Subscription, error)
}

type MQTTBroker struct {
	URL        string
	CAFile     string
	RequireTLS bool
}

var errBroker = errors.New("browser transport: broker unavailable")

// Open proves the app secret using the existing broker authentication and ACL.
// The subscription is exact, clean, and non-resumable; reconnection needs sync.
func (b MQTTBroker) Open(ctx context.Context, appID, secret string) (Subscription, error) {
	if !binding.ValidID(appID) || !validAppSecret(secret) || (b.RequireTLS && !strings.HasPrefix(b.URL, "mqtts://")) {
		return nil, errBroker
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, errBroker
	}
	s := &mqttSubscription{frames: make(chan []byte, 64), done: make(chan struct{})}
	opts := mqtt.NewClientOptions().AddBroker(b.URL).
		SetClientID("iot-browser-" + hex.EncodeToString(nonce[:])).
		SetUsername("app:" + appID).SetPassword(secret).
		SetCleanSession(true).SetAutoReconnect(false).SetConnectRetry(false).
		SetConnectTimeout(5 * time.Second).SetWriteTimeout(5 * time.Second).
		SetKeepAlive(20 * time.Second).SetPingTimeout(5 * time.Second).
		SetConnectionLostHandler(func(mqtt.Client, error) { s.stop() })
	if strings.HasPrefix(b.URL, "mqtts://") {
		tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
		if b.CAFile != "" {
			pem, err := os.ReadFile(b.CAFile)
			if err != nil {
				return nil, errBroker
			}
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(pem) {
				return nil, errBroker
			}
			tlsConfig.RootCAs = pool
		}
		opts.SetTLSConfig(tlsConfig)
	}
	s.client = mqtt.NewClient(opts)
	if !awaitToken(ctx, s.client.Connect()) {
		s.Close()
		return nil, errBroker
	}
	topic := channel.AppRecvTopic(appID)
	token := s.client.Subscribe(topic, 1, func(_ mqtt.Client, message mqtt.Message) {
		if message.Topic() != topic || message.Retained() {
			return
		}
		if len(message.Payload()) > maxFrameBytes {
			s.stop()
			return
		}
		body := append([]byte(nil), message.Payload()...)
		select {
		case <-s.done:
		case s.frames <- body:
		default:
			// A missing authoritative event must become disconnection, not success.
			s.stop()
		}
	})
	if !awaitToken(ctx, token) {
		s.Close()
		return nil, errBroker
	}
	if granted, ok := token.(*mqtt.SubscribeToken).Result()[topic]; !ok || granted == 0x80 {
		s.Close()
		return nil, errBroker
	}
	return s, nil
}

func awaitToken(ctx context.Context, token mqtt.Token) bool {
	select {
	case <-ctx.Done():
		return false
	case <-token.Done():
		return token.Error() == nil
	}
}

type mqttSubscription struct {
	client mqtt.Client
	frames chan []byte
	done   chan struct{}
	once   sync.Once
	close  sync.Once
}

func (s *mqttSubscription) Frames() <-chan []byte { return s.frames }
func (s *mqttSubscription) Done() <-chan struct{} { return s.done }
func (s *mqttSubscription) stop()                 { s.once.Do(func() { close(s.done) }) }
func (s *mqttSubscription) Close() {
	s.stop()
	s.close.Do(func() { s.client.Disconnect(0) })
}
