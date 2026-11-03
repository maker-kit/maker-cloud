// Package relay implements the cloud relay boundary. It derives the source
// principal from an authenticated MQTT ingress topic, validates the Frame
// header, asks the repository for authorization, and republishes the original
// bytes without encoding or inspecting payload semantics.
package relay

import (
	"context"
	"errors"

	"github.com/iot-kit/sdk/cloud-sdk/binding"
	"github.com/iot-kit/sdk/cloud-sdk/channel"
	"github.com/iot-kit/sdk/cloud-sdk/frame"
)

var (
	ErrInvalidIngress = errors.New("relay: invalid ingress topic")
	ErrBadFrame       = errors.New("relay: malformed frame")
	ErrSourceMismatch = errors.New("relay: source does not match ingress")
	ErrInvalidTarget  = errors.New("relay: target role or id is invalid")
	ErrDenied         = errors.New("relay: denied")
	ErrForbidden      = errors.New("relay: forbidden")
	ErrDelivery       = errors.New("relay: delivery failed")
)

// Authorizer is the narrow persistence boundary needed by the relay.
// binding.Repository satisfies it.
type Authorizer interface {
	GetApp(ctx context.Context, ownershipRef, appID string) (binding.App, error)
	AuthorizeRelay(ctx context.Context, source, target binding.Principal) error
}

// Relay is the single Frame relay path shared by MQTT and MCP.
type Relay struct {
	repo Authorizer
	ch   channel.Channel
}

func New(repo Authorizer, ch channel.Channel) *Relay {
	return &Relay{repo: repo, ch: ch}
}

// HandleIngress handles one message received from a cloud subscription. The
// actual topic, not Frame.source, establishes the source principal.
func (r *Relay) HandleIngress(ctx context.Context, actualTopic string, raw []byte) error {
	ingress, err := channel.ParseIngress(actualTopic)
	if err != nil {
		return ErrInvalidIngress
	}
	source := binding.Principal{Kind: binding.ResourceApp, ID: ingress.ID}
	if ingress.Kind == channel.IngressDevice {
		source.Kind = binding.ResourceDevice
	}
	return r.handle(ctx, source, raw)
}

// RelayAsApp is the MCP entry. It first proves that the approved ownership
// context contains the app, then enters the same relay path as MQTT.
func (r *Relay) RelayAsApp(ctx context.Context, ownershipRef, appID string, raw []byte) error {
	if !binding.ValidID(appID) || ownershipRef == "" {
		return ErrForbidden
	}
	app, err := r.repo.GetApp(ctx, ownershipRef, appID)
	if errors.Is(err, binding.ErrNotFound) || errors.Is(err, binding.ErrForbidden) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if app.Status != binding.StatusActive {
		return ErrForbidden
	}
	return r.handle(ctx, binding.Principal{Kind: binding.ResourceApp, ID: appID}, raw)
}

func (r *Relay) handle(ctx context.Context, source binding.Principal, raw []byte) error {
	f, err := frame.Decode(raw)
	if err != nil {
		return ErrBadFrame
	}
	if !validFrameHeader(f) {
		return ErrBadFrame
	}
	if !matchesSource(source, f.Source) || f.Source.Id != source.ID {
		return ErrSourceMismatch
	}

	target := principalForAddr(f.Target)
	if !validDirection(source.Kind, target.Kind) || !binding.ValidID(target.ID) {
		return ErrInvalidTarget
	}
	if err := r.repo.AuthorizeRelay(ctx, source, target); err != nil {
		if errors.Is(err, binding.ErrInvalidArgument) {
			return ErrBadFrame
		}
		if errors.Is(err, binding.ErrNotFound) || errors.Is(err, binding.ErrForbidden) {
			return ErrDenied
		}
		return err
	}
	if err := r.ch.Publish(targetTopic(target), raw); err != nil {
		return errors.Join(ErrDelivery, err)
	}
	return nil
}

func validFrameHeader(f frame.Frame) bool {
	switch f.Kind {
	case frame.KindReq, frame.KindResp:
		return f.RequestId != nil
	case frame.KindEvent:
		return f.RequestId == nil
	default:
		return false
	}
}

func matchesSource(source binding.Principal, addr frame.Addr) bool {
	switch source.Kind {
	case binding.ResourceApp:
		return addr.Role == frame.RoleClient
	case binding.ResourceDevice:
		return addr.Role == frame.RoleDevice
	default:
		return false
	}
}

func principalForAddr(addr frame.Addr) binding.Principal {
	switch addr.Role {
	case frame.RoleDevice:
		return binding.Principal{Kind: binding.ResourceDevice, ID: addr.Id}
	case frame.RoleClient:
		return binding.Principal{Kind: binding.ResourceApp, ID: addr.Id}
	default:
		return binding.Principal{}
	}
}

func validDirection(source, target binding.ResourceKind) bool {
	return source == binding.ResourceApp && target == binding.ResourceDevice ||
		source == binding.ResourceDevice && target == binding.ResourceApp
}

func targetTopic(target binding.Principal) string {
	if target.Kind == binding.ResourceDevice {
		return channel.DownTopic(target.ID)
	}
	return channel.AppRecvTopic(target.ID)
}
