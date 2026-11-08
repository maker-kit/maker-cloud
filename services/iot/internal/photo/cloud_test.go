package photo

import (
	"context"
	"testing"

	"github.com/iot-kit/sdk/cloud-sdk/core"
)

type relayRecorder struct {
	core.Service
	outbound int
	inbound  int
}

func (r *relayRecorder) RelayAsApp(context.Context, string, string, []byte) error {
	r.outbound++
	return nil
}

func (r *relayRecorder) HandleMQTTIngress(context.Context, string, []byte) error {
	r.inbound++
	return nil
}

func boundCloudForTest(t *testing.T) (*BindingAwareCloud, *relayRecorder) {
	t.Helper()
	service, _, _, _ := testService()
	if _, err := service.BindCamera(context.Background(), "demo-owner", testCamera()); err != nil {
		t.Fatal(err)
	}
	recorder := &relayRecorder{}
	return NewBindingAwareCloud(recorder, service), recorder
}

func TestBindingAwareCloudChecksOutboundCaptureDevice(t *testing.T) {
	cloud, recorder := boundCloudForTest(t)
	valid := []byte(`{"source":{"role":"client","id":"A"},"target":{"role":"device","id":"camera-A"},"kind":"req","request_id":1,"payload":{"method":"device.camera.capture","params":{"device_id":"A"}}}`)
	if err := cloud.RelayAsApp(context.Background(), "demo-owner", "A", valid); err != nil {
		t.Fatal(err)
	}
	if recorder.outbound != 1 {
		t.Fatalf("outbound calls = %d", recorder.outbound)
	}

	invalid := []byte(`{"source":{"role":"client","id":"A"},"target":{"role":"device","id":"camera-A"},"kind":"req","request_id":2,"payload":{"method":"device.camera.capture","params":{"device_id":"other"}}}`)
	if err := cloud.RelayAsApp(context.Background(), "demo-owner", "A", invalid); core.CodeOf(err) != core.CodeForbidden {
		t.Fatalf("error = %v", err)
	}
	if recorder.outbound != 1 {
		t.Fatalf("invalid frame reached relay, calls = %d", recorder.outbound)
	}
}

func TestBindingAwareCloudChecksInboundCameraIdentityAndBinding(t *testing.T) {
	cloud, recorder := boundCloudForTest(t)
	valid := []byte(`{"source":{"role":"device","id":"camera-A"},"target":{"role":"client","id":"A"},"kind":"event","payload":{"method":"device.camera.state","params":{"device_id":"A","camera_id":"camera-A"}}}`)
	if err := cloud.HandleMQTTIngress(context.Background(), "iot/camera-A/up", valid); err != nil {
		t.Fatal(err)
	}
	if recorder.inbound != 1 {
		t.Fatalf("inbound calls = %d", recorder.inbound)
	}

	if err := cloud.HandleMQTTIngress(context.Background(), "iot/other/up", valid); core.CodeOf(err) != core.CodeInvalidArgument {
		t.Fatalf("error = %v", err)
	}
	if recorder.inbound != 1 {
		t.Fatalf("invalid topic reached relay, calls = %d", recorder.inbound)
	}
}

func TestBindingAwareCloudChecksMQTTAppCaptureBinding(t *testing.T) {
	cloud, recorder := boundCloudForTest(t)
	raw := []byte(`{"source":{"role":"client","id":"A"},"target":{"role":"device","id":"camera-A"},"kind":"req","request_id":1,"payload":{"method":"device.camera.capture","params":{"device_id":"A"}}}`)
	if err := cloud.HandleMQTTIngress(context.Background(), "app/A/send", raw); err != nil {
		t.Fatal(err)
	}
	if recorder.inbound != 1 {
		t.Fatalf("inbound calls = %d", recorder.inbound)
	}
}

func TestBindingAwareCloudRestrictsCameraPrincipalToCameraDomain(t *testing.T) {
	cloud, recorder := boundCloudForTest(t)
	outbound := []byte(`{"source":{"role":"client","id":"A"},"target":{"role":"device","id":"camera-A"},"kind":"req","request_id":1,"payload":{"method":"device.job.start","params":{}}}`)
	if err := cloud.RelayAsApp(context.Background(), "demo-owner", "A", outbound); core.CodeOf(err) != core.CodeForbidden {
		t.Fatalf("outbound error = %v", err)
	}

	inbound := []byte(`{"source":{"role":"device","id":"camera-A"},"target":{"role":"client","id":"A"},"kind":"event","payload":{"method":"device.job.state","params":{}}}`)
	if err := cloud.HandleMQTTIngress(context.Background(), "iot/camera-A/up", inbound); core.CodeOf(err) != core.CodeForbidden {
		t.Fatalf("inbound error = %v", err)
	}
	if recorder.outbound != 0 || recorder.inbound != 0 {
		t.Fatalf("restricted frames reached relay: outbound=%d inbound=%d", recorder.outbound, recorder.inbound)
	}
}

func TestBindingAwareCloudLeavesNonCameraFramesOpaque(t *testing.T) {
	service, _, _, _ := testService()
	recorder := &relayRecorder{}
	cloud := NewBindingAwareCloud(recorder, service)
	raw := []byte(`{"source":{"role":"client","id":"A"},"target":{"role":"device","id":"A"},"kind":"req","request_id":1,"payload":{"method":"device.job.start","params":{"device_id":"untrusted-but-opaque"}}}`)
	if err := cloud.RelayAsApp(context.Background(), "demo-owner", "A", raw); err != nil {
		t.Fatal(err)
	}
	if recorder.outbound != 1 {
		t.Fatalf("outbound calls = %d", recorder.outbound)
	}
}
