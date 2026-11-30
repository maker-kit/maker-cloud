package browsertransport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// The isolated broker fixture checks real Paho CONNECT/SUBSCRIBE packets. It
// never authenticates to, provisions, or publishes on the shared broker.
func TestMQTTAuthenticatesExactAppAndWaitsForSubscriptionACK(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprint("denied=", denied), func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			brokerResult := make(chan error, 1)
			go func() { brokerResult <- serveMQTTFixture(listener, denied) }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			sub, err := (MQTTBroker{URL: "mqtt://" + listener.Addr().String()}).Open(ctx, "browser-a", testSecret())
			if denied {
				if err == nil {
					sub.Close()
					t.Fatal("denied SUBACK accepted")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer sub.Close()
				select {
				case raw := <-sub.Frames():
					if string(raw) != `{"fixture":"live"}` {
						t.Fatal("retained stale Frame was delivered")
					}
				case <-ctx.Done():
					t.Fatal("live Frame not delivered")
				}
				select {
				case <-sub.Done():
				case <-ctx.Done():
					t.Fatal("broker disconnect not reported")
				}
			}
			if err := <-brokerResult; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func serveMQTTFixture(listener net.Listener, denied bool) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	reader := bufio.NewReader(conn)
	packetType, connect, err := readMQTTPacket(reader)
	if err != nil || packetType != 0x10 || len(connect) < 12 || connect[7]&2 == 0 {
		return fmt.Errorf("expected clean-session CONNECT")
	}
	payload := connect[10:]
	_, payload, err = mqttString(payload) // server-generated random client ID
	if err != nil {
		return err
	}
	username, payload, err := mqttString(payload)
	if err != nil || username != "app:browser-a" {
		return fmt.Errorf("unexpected MQTT app principal")
	}
	password, _, err := mqttString(payload)
	if err != nil || password != testSecret() {
		return fmt.Errorf("MQTT app credential not used")
	}
	if _, err := conn.Write([]byte{0x20, 2, 0, 0}); err != nil {
		return err
	}
	packetType, subscription, err := readMQTTPacket(reader)
	if err != nil || packetType != 0x82 || len(subscription) < 5 {
		return fmt.Errorf("expected SUBSCRIBE")
	}
	topic, rest, err := mqttString(subscription[2:])
	if err != nil || topic != "app/browser-a/recv" || !bytes.Equal(rest, []byte{1}) {
		return fmt.Errorf("subscription was not one exact app recv topic")
	}
	qos := byte(1)
	if denied {
		qos = 0x80
	}
	if _, err := conn.Write([]byte{0x90, 3, subscription[0], subscription[1], qos}); err != nil {
		return err
	}
	if denied {
		return nil
	}
	for i, body := range []string{`{"fixture":"retained"}`, `{"fixture":"live"}`} {
		payload := append([]byte{0, byte(len(topic))}, []byte(topic)...)
		payload = append(payload, []byte(body)...)
		header := byte(0x30)
		if i == 0 {
			header = 0x31 // retained messages must never replay stale terminal state
		}
		if _, err := conn.Write(append([]byte{header, byte(len(payload))}, payload...)); err != nil {
			return err
		}
	}
	return nil
}

func readMQTTPacket(reader *bufio.Reader) (byte, []byte, error) {
	header, err := reader.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	length, multiplier := 0, 1
	for i := 0; i < 4; i++ {
		digit, err := reader.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		length += int(digit&127) * multiplier
		if digit&128 == 0 {
			body := make([]byte, length)
			_, err := io.ReadFull(reader, body)
			return header, body, err
		}
		multiplier *= 128
	}
	return 0, nil, fmt.Errorf("invalid fixture MQTT packet")
}

func mqttString(raw []byte) (string, []byte, error) {
	if len(raw) < 2 {
		return "", nil, io.ErrUnexpectedEOF
	}
	length := int(binary.BigEndian.Uint16(raw))
	if len(raw) < length+2 {
		return "", nil, io.ErrUnexpectedEOF
	}
	return string(raw[2 : length+2]), raw[length+2:], nil
}
