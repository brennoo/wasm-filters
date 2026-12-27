//go:build !wasm

package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/proxytest"
	"github.com/proxy-wasm/proxy-wasm-go-sdk/proxywasm/types"
)

func uint64Bytes(v uint64) []byte {
	buf := make([]byte, 8)
	binary.LittleEndian.PutUint64(buf, v)
	return buf
}

func headerValue(headers [][2]string, key string) (string, bool) {
	for _, h := range headers {
		if h[0] == key {
			return h[1], true
		}
	}
	return "", false
}

func findHeader(headers []*Header, key string) (string, bool) {
	for _, h := range headers {
		if h.Key == key {
			return h.Value, true
		}
	}
	return "", false
}

func TestPluginConfigDefaultsAndOverrides(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		want    pluginConfig
		wantLog bool
	}{
		{
			name:   "empty config uses defaults",
			config: "",
			want: pluginConfig{
				serverAddress:        "trace_analyzer",
				authority:            "apiclarity",
				telemetryPath:        "/api/telemetry",
				traceSamplingCluster: "trace-sampling-manager",
				traceSamplingEnabled: false,
				serviceMesh:          "istio",
			},
		},
		{
			name:   "custom overrides with bool true",
			config: `{"server_address":"outbound|9000||apiscope.default.svc.cluster.local","authority":"apiscope","path":"/ingest","trace_sampling_cluster":"sampling","trace_sampling_enabled":true,"service_mesh":"kuma"}`,
			want: pluginConfig{
				serverAddress:        "outbound|9000||apiscope.default.svc.cluster.local",
				authority:            "apiscope",
				telemetryPath:        "/ingest",
				traceSamplingCluster: "sampling",
				traceSamplingEnabled: true,
				serviceMesh:          "kuma",
			},
		},
		{
			name:   "custom overrides with string true",
			config: `{"server_address":"custom_cluster","trace_sampling_enabled":"true"}`,
			want: pluginConfig{
				serverAddress:        "custom_cluster",
				authority:            "apiclarity",
				telemetryPath:        "/api/telemetry",
				traceSamplingCluster: "trace-sampling-manager",
				traceSamplingEnabled: true,
				serviceMesh:          "istio",
			},
		},
		{
			name:    "unsupported service mesh falls back to istio",
			config:  `{"service_mesh":"linkerd","trace_sampling_enabled":"false"}`,
			wantLog: true,
			want: pluginConfig{
				serverAddress:        "trace_analyzer",
				authority:            "apiclarity",
				telemetryPath:        "/api/telemetry",
				traceSamplingCluster: "trace-sampling-manager",
				traceSamplingEnabled: false,
				serviceMesh:          "istio",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opt := proxytest.NewEmulatorOption().
				WithVMContext(&vmContext{}).
				WithPluginConfiguration([]byte(tc.config))
			host, reset := proxytest.NewHostEmulator(opt)
			defer reset()

			got := readPluginConfig()
			if got != tc.want {
				t.Fatalf("readPluginConfig() = %+v, want %+v", got, tc.want)
			}
			if tc.wantLog && len(host.GetWarnLogs()) == 0 {
				t.Fatalf("expected warning log for unsupported service_mesh")
			}
		})
	}
}

func TestHttpLifecycleAndTelemetryJSON(t *testing.T) {
	cfg := `{"server_address":"custom_collector","authority":"apiscope","path":"/ingest","service_mesh":"istio","trace_sampling_enabled":false}`
	opt := proxytest.NewEmulatorOption().
		WithVMContext(&vmContext{}).
		WithPluginConfiguration([]byte(cfg)).
		WithProperty([]string{"destination", "address"}, []byte("10.0.0.10:8080")).
		WithProperty([]string{"source", "address"}, []byte("10.0.0.20:54321")).
		WithProperty([]string{"upstream_host_metadata", "filter_metadata", "istio", "workload"}, []byte("catalogue;sock-shop;catalogue;latest;Kubernetes")).
		WithProperty([]string{"request", "time"}, uint64Bytes(1700000000123*1_000_000)).
		WithProperty([]string{"request", "duration"}, uint64Bytes(45*1_000_000))

	host, reset := proxytest.NewHostEmulator(opt)
	defer reset()

	if st := host.StartPlugin(); st != types.OnPluginStartStatusOK {
		t.Fatalf("StartPlugin() = %v, want OK", st)
	}

	id := host.InitializeHttpContext()
	reqHeaders := [][2]string{
		{":authority", "catalogue"},
		{":path", `/items?q="foo"&bar=\baz`},
		{":method", "POST"},
		{"x-request-id", "req-abc"},
		{"x-custom", `a"b\c`},
		{"x-envoy-internal", "true"},
	}
	if act := host.CallOnRequestHeaders(id, reqHeaders, false); act != types.ActionContinue {
		t.Fatalf("CallOnRequestHeaders() = %v, want Continue", act)
	}
	reqBody := []byte(`{"name":"socks"}`)
	if act := host.CallOnRequestBody(id, reqBody, true); act != types.ActionContinue {
		t.Fatalf("CallOnRequestBody() = %v, want Continue", act)
	}

	respHeaders := [][2]string{
		{":status", "201"},
		{"content-type", "application/json"},
		{"x-envoy-upstream-service-time", "12"},
	}
	if act := host.CallOnResponseHeaders(id, respHeaders, false); act != types.ActionContinue {
		t.Fatalf("CallOnResponseHeaders() = %v, want Continue", act)
	}
	respBody := []byte(`{"id":"123"}`)
	if act := host.CallOnResponseBody(id, respBody, true); act != types.ActionContinue {
		t.Fatalf("CallOnResponseBody() = %v, want Continue", act)
	}

	host.CompleteHttpContext(id)

	callouts := host.GetCalloutAttributesFromContext(id)
	if len(callouts) != 1 {
		t.Fatalf("got %d callouts, want 1", len(callouts))
	}
	co := callouts[0]
	if co.Upstream != "custom_collector" {
		t.Fatalf("callout upstream = %q, want %q", co.Upstream, "custom_collector")
	}
	if v, _ := headerValue(co.Headers, ":authority"); v != "apiscope" {
		t.Fatalf("callout :authority = %q, want %q", v, "apiscope")
	}
	if v, _ := headerValue(co.Headers, ":path"); v != "/ingest" {
		t.Fatalf("callout :path = %q, want %q", v, "/ingest")
	}

	var got Telemetry
	if err := json.Unmarshal(co.Body, &got); err != nil {
		t.Fatalf("failed to unmarshal telemetry JSON %q: %v", string(co.Body), err)
	}
	if got.DestinationNamespace != "sock-shop" {
		t.Errorf("DestinationNamespace = %q, want %q", got.DestinationNamespace, "sock-shop")
	}
	if got.DestinationWorkload != "catalogue" {
		t.Errorf("DestinationWorkload = %q, want %q", got.DestinationWorkload, "catalogue")
	}
	if got.DestinationAddress != "10.0.0.10:8080" {
		t.Errorf("DestinationAddress = %q, want %q", got.DestinationAddress, "10.0.0.10:8080")
	}
	if got.SourceAddress != "10.0.0.20:54321" {
		t.Errorf("SourceAddress = %q, want %q", got.SourceAddress, "10.0.0.20:54321")
	}
	if got.Request.Host != "catalogue.sock-shop" {
		t.Errorf("Request.Host = %q, want %q", got.Request.Host, "catalogue.sock-shop")
	}
	if got.Request.Path != `/items?q="foo"&bar=\baz` {
		t.Errorf("Request.Path = %q, want escaped query string preserved", got.Request.Path)
	}
	if got.RequestID != "req-abc" {
		t.Errorf("RequestID = %q, want %q", got.RequestID, "req-abc")
	}
	if v, ok := findHeader(got.Request.Common.Headers, "x-custom"); !ok || v != `a"b\c` {
		t.Errorf("x-custom header = (%q, %v), want (%q, true)", v, ok, `a"b\c`)
	}
	if _, ok := findHeader(got.Request.Common.Headers, ":authority"); ok {
		t.Errorf("expected pseudo-header :authority to be stripped")
	}
	if _, ok := findHeader(got.Request.Common.Headers, "x-envoy-internal"); ok {
		t.Errorf("expected x-envoy-internal header to be stripped")
	}
	if _, ok := findHeader(got.Response.Common.Headers, "x-envoy-upstream-service-time"); ok {
		t.Errorf("expected x-envoy-upstream-service-time header to be stripped")
	}
	decodedReq, err := base64.StdEncoding.DecodeString(got.Request.Common.Body)
	if err != nil || string(decodedReq) != string(reqBody) {
		t.Errorf("decoded request body = (%q, %v), want %q", string(decodedReq), err, string(reqBody))
	}
	decodedResp, err := base64.StdEncoding.DecodeString(got.Response.Common.Body)
	if err != nil || string(decodedResp) != string(respBody) {
		t.Errorf("decoded response body = (%q, %v), want %q", string(decodedResp), err, string(respBody))
	}
	if got.Request.Common.Time != 1700000000123 {
		t.Errorf("Request.Common.Time = %d, want 1700000000123", got.Request.Common.Time)
	}
	if got.Response.Common.Time != 1700000000168 {
		t.Errorf("Response.Common.Time = %d, want 1700000000168", got.Response.Common.Time)
	}
}

func TestOnHttpStreamDoneMissingTimePropertiesNoPanic(t *testing.T) {
	tests := []struct {
		name  string
		props map[string][]byte
	}{
		{
			name:  "missing time and duration",
			props: nil,
		},
		{
			name: "short time and duration slices",
			props: map[string][]byte{
				"time":     {1, 2, 3},
				"duration": {4, 5},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opt := proxytest.NewEmulatorOption().
				WithVMContext(&vmContext{}).
				WithPluginConfiguration([]byte(`{}`)).
				WithProperty([]string{"destination", "address"}, []byte("10.0.0.10:8080"))
			for k, v := range tc.props {
				opt.WithProperty([]string{"request", k}, v)
			}

			host, reset := proxytest.NewHostEmulator(opt)
			defer reset()

			if st := host.StartPlugin(); st != types.OnPluginStartStatusOK {
				t.Fatalf("StartPlugin() = %v, want OK", st)
			}

			id := host.InitializeHttpContext()
			host.CallOnRequestHeaders(id, [][2]string{{":authority", "svc.ns"}, {":path", "/ok"}, {":method", "GET"}}, true)
			host.CallOnResponseHeaders(id, [][2]string{{":status", "200"}}, true)
			host.CompleteHttpContext(id)

			callouts := host.GetCalloutAttributesFromContext(id)
			if len(callouts) != 1 {
				t.Fatalf("got %d callouts, want 1", len(callouts))
			}
			var got Telemetry
			if err := json.Unmarshal(callouts[0].Body, &got); err != nil {
				t.Fatalf("failed to unmarshal telemetry JSON: %v", err)
			}
			if got.Request.Common.Time != 0 || got.Response.Common.Time != 0 {
				t.Errorf("expected zero timestamps, got req=%d resp=%d", got.Request.Common.Time, got.Response.Common.Time)
			}
		})
	}
}

func TestTraceSamplingEnabled(t *testing.T) {
	cfg := `{"server_address":"collector","authority":"apiscope","trace_sampling_cluster":"custom-sampler","trace_sampling_enabled":true}`
	opt := proxytest.NewEmulatorOption().
		WithVMContext(&vmContext{}).
		WithPluginConfiguration([]byte(cfg)).
		WithProperty([]string{"destination", "address"}, []byte("10.0.0.10:8080")).
		WithProperty([]string{"upstream_host_metadata", "filter_metadata", "istio", "workload"}, []byte("catalogue;sock-shop;catalogue;latest;Kubernetes"))

	host, reset := proxytest.NewHostEmulator(opt)
	defer reset()

	if st := host.StartPlugin(); st != types.OnPluginStartStatusOK {
		t.Fatalf("StartPlugin() = %v, want OK", st)
	}

	pluginCallouts := host.GetCalloutAttributesFromContext(proxytest.PluginContextID)
	if len(pluginCallouts) != 1 {
		t.Fatalf("got %d plugin callouts, want 1", len(pluginCallouts))
	}
	co := pluginCallouts[0]
	if co.Upstream != "custom-sampler" {
		t.Fatalf("sampling callout upstream = %q, want %q", co.Upstream, "custom-sampler")
	}
	if v, _ := headerValue(co.Headers, ":authority"); v != "apiscope" {
		t.Fatalf("sampling callout :authority = %q, want %q", v, "apiscope")
	}
	if v, _ := headerValue(co.Headers, ":path"); v != "/api/hostsToTrace" {
		t.Fatalf("sampling callout :path = %q, want %q", v, "/api/hostsToTrace")
	}

	host.CallOnHttpCallResponse(
		co.CalloutID,
		[][2]string{{":status", "200"}, {"content-type", "application/json"}},
		nil,
		[]byte(`{"hosts":["catalogue.sock-shop:8080"]}`),
	)

	// Matching host should dispatch telemetry.
	matchID := host.InitializeHttpContext()
	host.CallOnRequestHeaders(matchID, [][2]string{{":authority", "catalogue"}, {":path", "/items"}, {":method", "GET"}}, true)
	host.CallOnResponseHeaders(matchID, [][2]string{{":status", "200"}}, true)
	host.CompleteHttpContext(matchID)

	if got := len(host.GetCalloutAttributesFromContext(matchID)); got != 1 {
		t.Fatalf("matching host callouts = %d, want 1", got)
	}

	// Non-matching host should be skipped.
	skipID := host.InitializeHttpContext()
	host.CallOnRequestHeaders(skipID, [][2]string{{":authority", "other.default"}, {":path", "/health"}, {":method", "GET"}}, true)
	host.CallOnResponseHeaders(skipID, [][2]string{{":status", "200"}}, true)
	host.CompleteHttpContext(skipID)

	if got := len(host.GetCalloutAttributesFromContext(skipID)); got != 0 {
		t.Fatalf("non-matching host callouts = %d, want 0", got)
	}
}

func TestKumaMetadataDetection(t *testing.T) {
	cfg := `{"service_mesh":"kuma"}`
	opt := proxytest.NewEmulatorOption().
		WithVMContext(&vmContext{}).
		WithPluginConfiguration([]byte(cfg)).
		WithProperty([]string{"destination", "address"}, []byte("10.0.0.10:8080")).
		WithProperty([]string{"upstream_host_metadata", "filter_metadata", "envoy.lb", "k8s.kuma.io/namespace"}, []byte("payments")).
		WithProperty([]string{"upstream_host_metadata", "filter_metadata", "envoy.lb", "kuma.io/service"}, []byte("ledger_payments_svc_8080"))

	host, reset := proxytest.NewHostEmulator(opt)
	defer reset()

	if st := host.StartPlugin(); st != types.OnPluginStartStatusOK {
		t.Fatalf("StartPlugin() = %v, want OK", st)
	}

	id := host.InitializeHttpContext()
	host.CallOnRequestHeaders(id, [][2]string{{":authority", "ledger"}, {":path", "/v1/balance"}, {":method", "GET"}}, true)
	host.CallOnResponseHeaders(id, [][2]string{{":status", "200"}}, true)
	host.CompleteHttpContext(id)

	callouts := host.GetCalloutAttributesFromContext(id)
	if len(callouts) != 1 {
		t.Fatalf("got %d callouts, want 1", len(callouts))
	}
	var got Telemetry
	if err := json.Unmarshal(callouts[0].Body, &got); err != nil {
		t.Fatalf("failed to unmarshal telemetry JSON: %v", err)
	}
	if got.DestinationNamespace != "payments" {
		t.Errorf("DestinationNamespace = %q, want %q", got.DestinationNamespace, "payments")
	}
	if got.DestinationWorkload != "ledger_payments_svc_8080" {
		t.Errorf("DestinationWorkload = %q, want %q", got.DestinationWorkload, "ledger_payments_svc_8080")
	}
	if got.Request.Host != "ledger.payments" {
		t.Errorf("Request.Host = %q, want %q", got.Request.Host, "ledger.payments")
	}
}
