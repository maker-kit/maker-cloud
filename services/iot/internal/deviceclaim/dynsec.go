package deviceclaim

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const (
	dynsecRequestTopic  = "$CONTROL/dynamic-security/v1"
	dynsecResponseTopic = "$CONTROL/dynamic-security/v1/response"
)

type DynSecConfig struct {
	URL           string
	AdminUsername string
	AdminPassword string
	CAFile        string
	RequireTLS    bool
	Timeout       time.Duration
}

type DynSecProvisioner struct{ cfg DynSecConfig }

func NewDynSecProvisioner(cfg DynSecConfig) (*DynSecProvisioner, error) {
	if strings.TrimSpace(cfg.URL) == "" || strings.TrimSpace(cfg.AdminUsername) == "" || cfg.AdminPassword == "" {
		return nil, ErrInvalidArgument
	}
	if cfg.RequireTLS && !strings.HasPrefix(cfg.URL, "mqtts://") {
		return nil, ErrInvalidArgument
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	return &DynSecProvisioner{cfg: cfg}, nil
}

func (p *DynSecProvisioner) EnsurePrincipal(ctx context.Context, kind, id, password string) error {
	if (kind != "device" && kind != "app") || !validID(id) || !validSecret(password) {
		return ErrInvalidArgument
	}
	admin, responses, err := p.connect(ctx, p.cfg.AdminUsername, p.cfg.AdminPassword, true)
	if err != nil {
		return err
	}
	defer admin.Disconnect(250)

	username, role, publishTopic, subscribeTopic := principalContract(kind, id)
	exists, err := p.clientExists(ctx, admin, responses, username)
	if err != nil {
		return err
	}
	if exists {
		if err := p.probePrincipal(ctx, username, password); err != nil {
			return ErrConflict
		}
	} else {
		roleExists, roleErr := p.roleExists(ctx, admin, responses, role)
		if roleErr != nil {
			return roleErr
		}
		if roleExists {
			return ErrConflict
		}
		if err := p.command(ctx, admin, responses, map[string]any{
			"command": "createClient", "username": username, "password": password,
		}); err != nil {
			return err
		}
	}

	commands := []map[string]any{
		{"command": "createRole", "rolename": role},
		{"command": "addRoleACL", "rolename": role, "acltype": "publishClientSend", "topic": publishTopic, "allow": true, "priority": -1},
		{"command": "addRoleACL", "rolename": role, "acltype": "subscribePattern", "topic": subscribeTopic, "allow": true, "priority": -1},
	}
	for _, command := range commands {
		if err := p.command(ctx, admin, responses, command); err != nil && !alreadyExists(err) {
			return err
		}
	}
	response, err := p.commandResponse(ctx, admin, responses, map[string]any{"command": "getClient", "username": username})
	if err != nil {
		return err
	}
	if !clientHasRole(response, username, role) {
		return p.command(ctx, admin, responses, map[string]any{"command": "addClientRole", "username": username, "rolename": role, "priority": -1})
	}
	return nil
}

func clientHasRole(body []byte, username, role string) bool {
	var envelope struct {
		Responses []struct {
			Data struct {
				Client struct {
					Username string `json:"username"`
					Roles    []struct {
						Role string `json:"rolename"`
					} `json:"roles"`
				} `json:"client"`
			} `json:"data"`
		} `json:"responses"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Responses) != 1 || envelope.Responses[0].Data.Client.Username != username {
		return false
	}
	for _, r := range envelope.Responses[0].Data.Client.Roles {
		if r.Role == role {
			return true
		}
	}
	return false
}

func (p *DynSecProvisioner) roleExists(ctx context.Context, client mqtt.Client, responses <-chan []byte, role string) (bool, error) {
	err := p.command(ctx, client, responses, map[string]any{"command": "getRole", "rolename": role})
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "not found") {
		return false, nil
	}
	return false, err
}

func (p *DynSecProvisioner) clientExists(ctx context.Context, client mqtt.Client, responses <-chan []byte, username string) (bool, error) {
	err := p.command(ctx, client, responses, map[string]any{"command": "getClient", "username": username})
	if err == nil {
		return true, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "not found") {
		return false, nil
	}
	return false, err
}

func (p *DynSecProvisioner) probePrincipal(ctx context.Context, username, password string) error {
	client, _, err := p.connect(ctx, username, password, false)
	if client != nil {
		client.Disconnect(250)
	}
	return err
}

func (p *DynSecProvisioner) connect(ctx context.Context, username, password string, subscribe bool) (mqtt.Client, <-chan []byte, error) {
	clientID, err := newRandomToken(12)
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	options := mqtt.NewClientOptions().
		AddBroker(p.cfg.URL).
		SetClientID("iot-onboarding-" + clientID).
		SetUsername(username).
		SetPassword(password).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectTimeout(p.cfg.Timeout).
		SetWriteTimeout(p.cfg.Timeout)
	if strings.HasPrefix(p.cfg.URL, "mqtts://") {
		tlsConfig, err := p.tlsConfig()
		if err != nil {
			return nil, nil, err
		}
		options.SetTLSConfig(tlsConfig)
	}
	client := mqtt.NewClient(options)
	token := client.Connect()
	if !waitMQTTToken(ctx, token, p.cfg.Timeout) || token.Error() != nil {
		return nil, nil, ErrUnavailable
	}
	responses := make(chan []byte, 16)
	if subscribe {
		token = client.Subscribe(dynsecResponseTopic, 1, func(_ mqtt.Client, message mqtt.Message) {
			body := append([]byte(nil), message.Payload()...)
			select {
			case responses <- body:
			default:
			}
		})
		if !waitMQTTToken(ctx, token, p.cfg.Timeout) || token.Error() != nil {
			client.Disconnect(250)
			return nil, nil, ErrUnavailable
		}
	}
	return client, responses, nil
}

func (p *DynSecProvisioner) command(ctx context.Context, client mqtt.Client, responses <-chan []byte, command map[string]any) error {
	_, err := p.commandResponse(ctx, client, responses, command)
	return err
}

func (p *DynSecProvisioner) commandResponse(ctx context.Context, client mqtt.Client, responses <-chan []byte, command map[string]any) ([]byte, error) {
	correlation, err := newRandomToken(12)
	if err != nil {
		return nil, ErrUnavailable
	}
	command["correlationData"] = correlation
	body, err := json.Marshal(map[string]any{"commands": []map[string]any{command}})
	if err != nil {
		return nil, ErrInvalidArgument
	}
	token := client.Publish(dynsecRequestTopic, 1, false, body)
	if !waitMQTTToken(ctx, token, p.cfg.Timeout) || token.Error() != nil {
		return nil, ErrUnavailable
	}
	timer := time.NewTimer(p.cfg.Timeout)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ErrUnavailable
		case <-timer.C:
			return nil, ErrUnavailable
		case response := <-responses:
			matched, responseErr := decodeDynSecResponse(response, correlation)
			if !matched {
				continue
			}
			return response, responseErr
		}
	}
}

func decodeDynSecResponse(body []byte, correlation string) (bool, error) {
	var envelope struct {
		Responses []struct {
			Command         string `json:"command"`
			Error           string `json:"error"`
			CorrelationData string `json:"correlationData"`
		} `json:"responses"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Responses) != 1 {
		return true, ErrUnavailable
	}
	if envelope.Responses[0].CorrelationData != correlation {
		return false, nil
	}
	if envelope.Responses[0].Error != "" {
		return true, fmt.Errorf("deviceclaim dynsec: %s", envelope.Responses[0].Error)
	}
	return true, nil
}

func (p *DynSecProvisioner) tlsConfig() (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if p.cfg.CAFile == "" {
		return config, nil
	}
	data, err := os.ReadFile(p.cfg.CAFile)
	if err != nil {
		return nil, errors.New("deviceclaim: broker CA is unreadable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, errors.New("deviceclaim: broker CA is invalid")
	}
	config.RootCAs = pool
	return config, nil
}

func principalContract(kind, id string) (string, string, string, string) {
	if kind == "device" {
		return "device:" + id, "device:" + id, "iot/" + id + "/up", "iot/" + id + "/down"
	}
	return "app:" + id, "app:" + id, "app/" + id + "/send", "app/" + id + "/recv"
}

func waitMQTTToken(ctx context.Context, token mqtt.Token, timeout time.Duration) bool {
	done := make(chan bool, 1)
	go func() { done <- token.WaitTimeout(timeout) }()
	select {
	case <-ctx.Done():
		return false
	case ok := <-done:
		return ok
	}
}

func alreadyExists(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "already exists") || strings.Contains(text, "already assigned") || strings.Contains(text, "duplicate")
}
