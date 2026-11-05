package channel

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

var (
	ErrPlaintextDisallowed = errors.New("channel: mqtts required")
	ErrConnectTimeout      = errors.New("channel: connect timeout")
	ErrInvalidConfig       = errors.New("channel: invalid MQTT config")
	ErrIngressQueueFull    = errors.New("channel: MQTT ingress queue full")
	ErrIngressClosed       = errors.New("channel: MQTT ingress dispatcher closed")
)

const mqttIngressQueueCapacity = 256

type ingressMessage struct {
	topic   string
	payload []byte
	handler func(topic string, payload []byte)
}

type ingressDispatcher struct {
	mu     sync.Mutex
	closed bool
	queue  chan ingressMessage
	done   chan struct{}
}

func newIngressDispatcher(capacity int) *ingressDispatcher {
	d := &ingressDispatcher{
		queue: make(chan ingressMessage, capacity),
		done:  make(chan struct{}),
	}
	go func() {
		defer close(d.done)
		for msg := range d.queue {
			msg.handler(msg.topic, msg.payload)
		}
	}()
	return d
}

func (d *ingressDispatcher) enqueue(msg ingressMessage) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return ErrIngressClosed
	}
	select {
	case d.queue <- msg:
		return nil
	default:
		// Overflow is fail-closed: drain only the already accepted FIFO and
		// reject every later delivery until the process recreates the channel.
		d.closed = true
		close(d.queue)
		return ErrIngressQueueFull
	}
}

func (d *ingressDispatcher) close() {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.queue)
	}
	d.mu.Unlock()
	<-d.done
}

// MQTTConfig is deployment configuration for the cloud broker principal.
type MQTTConfig struct {
	URL            string
	Username       string
	PasswordFile   string
	CAFile         string
	ClientID       string
	RequireTLS     bool
	ConnectTimeout time.Duration
	PublishTimeout time.Duration
}

// MQTT is the Paho-backed Channel implementation.
type MQTT struct {
	client         mqtt.Client
	publishTimeout time.Duration
	ingress        *ingressDispatcher
	shutdownOnce   sync.Once
	shutdownDone   chan struct{}
	mu             sync.RWMutex
	subscriptions  map[string]func(topic string, payload []byte)
}

// NewMQTT connects the cloud principal to Mosquitto.
func NewMQTT(ctx context.Context, cfg MQTTConfig) (*MQTT, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("parse broker URL: %w", err)
	}
	if u.Scheme != "mqtt" && u.Scheme != "mqtts" {
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidConfig, u.Scheme)
	}
	if cfg.RequireTLS && u.Scheme != "mqtts" {
		return nil, ErrPlaintextDisallowed
	}
	if cfg.RequireTLS && cfg.CAFile != "" {
		if _, err := os.Stat(cfg.CAFile); err != nil {
			return nil, fmt.Errorf("%w: broker CA file", ErrInvalidConfig)
		}
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	if cfg.PublishTimeout <= 0 {
		cfg.PublishTimeout = 5 * time.Second
	}
	if cfg.ClientID == "" {
		cfg.ClientID, err = randomClientID()
		if err != nil {
			return nil, err
		}
	}

	m := &MQTT{
		publishTimeout: cfg.PublishTimeout,
		ingress:        newIngressDispatcher(mqttIngressQueueCapacity),
		shutdownDone:   make(chan struct{}),
		subscriptions:  make(map[string]func(topic string, payload []byte)),
	}

	opts := mqtt.NewClientOptions().
		AddBroker(cfg.URL).
		SetClientID(cfg.ClientID).
		SetUsername(cfg.Username).
		SetCleanSession(false).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetResumeSubs(true).
		SetConnectTimeout(cfg.ConnectTimeout).
		SetKeepAlive(30 * time.Second).
		SetPingTimeout(10 * time.Second).
		SetOrderMatters(true).
		SetAutoAckDisabled(true).
		SetOnConnectHandler(func(client mqtt.Client) {
			m.restoreSubscriptions(client)
		})

	if cfg.PasswordFile != "" {
		password, err := readSecret(cfg.PasswordFile)
		if err != nil {
			m.ingress.close()
			return nil, fmt.Errorf("%w: broker password file", ErrInvalidConfig)
		}
		opts.SetPassword(password)
	}
	if u.Scheme == "mqtts" {
		tlsConfig, err := buildTLSConfig(u, cfg.CAFile)
		if err != nil {
			m.ingress.close()
			return nil, err
		}
		opts.SetTLSConfig(tlsConfig)
	}

	client := mqtt.NewClient(opts)
	token := client.Connect()
	if !waitToken(ctx, token, cfg.ConnectTimeout) {
		m.ingress.close()
		return nil, ErrConnectTimeout
	}
	if err := token.Error(); err != nil {
		m.ingress.close()
		return nil, fmt.Errorf("connect broker: %w", err)
	}
	m.client = client
	return m, nil
}

func buildTLSConfig(u *url.URL, caFile string) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: u.Hostname(),
	}
	if caFile == "" {
		return cfg, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read broker CA: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("channel: broker CA contains no certificates")
	}
	cfg.RootCAs = pool
	return cfg, nil
}

func readSecret(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	value := strings.TrimRight(string(raw), "\r\n")
	if value == "" {
		return "", errors.New("secret file is empty")
	}
	return value, nil
}

func randomClientID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate broker client id: %w", err)
	}
	// 兼容常量：clientID 前缀 "iot-cloud-" 保持不动，改动等同协议变更。
	return "iot-cloud-" + hex.EncodeToString(b[:]), nil
}

func (m *MQTT) Publish(topic string, payload []byte) error {
	if topic == "" {
		return ErrInvalidTopic
	}
	body := append([]byte(nil), payload...)
	token := m.client.Publish(topic, 1, false, body)
	if !token.WaitTimeout(m.publishTimeout) {
		return fmt.Errorf("publish %s: timeout", topic)
	}
	if err := token.Error(); err != nil {
		return fmt.Errorf("publish %s: %w", topic, err)
	}
	return nil
}

func (m *MQTT) Subscribe(filter string, handler func(topic string, payload []byte)) error {
	if filter == "" || handler == nil {
		return ErrInvalidTopic
	}
	m.mu.Lock()
	m.subscriptions[filter] = handler
	m.mu.Unlock()
	if err := m.subscribe(m.client, filter, handler); err != nil {
		m.mu.Lock()
		delete(m.subscriptions, filter)
		m.mu.Unlock()
		return err
	}
	return nil
}

func (m *MQTT) subscribe(client mqtt.Client, filter string, handler func(topic string, payload []byte)) error {
	token := client.Subscribe(filter, 1, func(_ mqtt.Client, msg mqtt.Message) {
		body := append([]byte(nil), msg.Payload()...)
		err := m.ingress.enqueue(ingressMessage{
			topic:   msg.Topic(),
			payload: body,
			handler: handler,
		})
		if err != nil {
			// Do not let the broker regard rejected QoS 1 ingress as accepted.
			log.Printf("channel: enqueue ingress topic=%s: %v", msg.Topic(), err)
			if errors.Is(err, ErrIngressQueueFull) {
				go m.shutdown(err)
			}
			return
		}
		msg.Ack()
	})
	if !token.WaitTimeout(m.publishTimeout) {
		return fmt.Errorf("subscribe %s: timeout", filter)
	}
	if err := token.Error(); err != nil {
		return fmt.Errorf("subscribe %s: %w", filter, err)
	}
	return nil
}

// restoreSubscriptions runs after every successful CONNECT, including the
// initial connection and automatic reconnects. The broker session may be gone
// after a restart, so relying on clean-session=false persistence alone would
// leave the cloud ingress silently unsubscribed.
func (m *MQTT) restoreSubscriptions(client mqtt.Client) {
	m.restoreSubscriptionsWith(func(filter string, handler func(topic string, payload []byte)) error {
		return m.subscribe(client, filter, handler)
	})
}

func (m *MQTT) restoreSubscriptionsWith(restore func(string, func(string, []byte)) error) {
	m.mu.RLock()
	subscriptions := make(map[string]func(topic string, payload []byte), len(m.subscriptions))
	for filter, handler := range m.subscriptions {
		subscriptions[filter] = handler
	}
	m.mu.RUnlock()

	for filter, handler := range subscriptions {
		if err := restore(filter, handler); err != nil {
			// Reconnect callbacks cannot return an error. Keep the topic name in
			// diagnostics, but never log payloads or credentials.
			mqtt.ERROR.Printf("channel: restore subscription %s: %v", filter, err)
		}
	}
}

func (m *MQTT) Close() error {
	m.shutdown(nil)
	return nil
}

func (m *MQTT) shutdown(cause error) {
	m.shutdownOnce.Do(func() {
		if cause != nil {
			log.Printf("channel: MQTT ingress failed closed: %v; restart required", cause)
		}
		// Accepted ingress is drained while publishing is still available.
		// Only then disconnect, leaving overflow and later deliveries unacked;
		// a restart with the same persistent client ID can receive them again.
		m.ingress.close()
		m.client.Disconnect(250)
		close(m.shutdownDone)
	})
	<-m.shutdownDone
}

func waitToken(ctx context.Context, token mqtt.Token, timeout time.Duration) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	case <-token.Done():
		return true
	}
}
