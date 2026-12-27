# Trace Exporter
## _Envoy WASM HTTP telemetry filter_

Envoy WASM filter that exports HTTP traffic (metadata, headers, and base64-encoded bodies) from an Envoy proxy to any backend for analysis.

By default, exports are sent as a `POST` request to `/api/telemetry` (`Content-Type: application/json`), in the format:
```go
type (
	Telemetry struct {
		DestinationAddress   string    `json:"destinationAddress,omitempty"`
		DestinationNamespace string    `json:"destinationNamespace,omitempty"`
		DestinationWorkload  string    `json:"destinationWorkload,omitempty"`
		Request              *Request  `json:"request,omitempty"`
		RequestID            string    `json:"requestID,omitempty"`
		Response             *Response `json:"response,omitempty"`
		Scheme               string    `json:"scheme,omitempty"`
		SourceAddress        string    `json:"sourceAddress,omitempty"`
	}

	Request struct {
		Common *Common `json:"common,omitempty"`
		Host   string  `json:"host,omitempty"`
		Method string  `json:"method,omitempty"`
		Path   string  `json:"path,omitempty"`
	}

	Response struct {
		Common     *Common `json:"common,omitempty"`
		StatusCode string  `json:"statusCode,omitempty"`
	}

	Common struct {
		TruncatedBody bool      `json:"TruncatedBody"`
		Body          string    `json:"body,omitempty"` // base64-encoded
		Headers       []*Header `json:"headers"`
		Version       string    `json:"version,omitempty"`
		Time          int64     `json:"time,omitzero"` // Unix timestamp in milliseconds
	}

	Header struct {
		Key   string `json:"key,omitempty"`
		Value string `json:"value,omitempty"`
	}
)
```

## Deploy & Configure

Deploy using an Istio `WasmPlugin` pointing at the public GHCR OCI image (`oci://ghcr.io/brennoo/wasm-filters:latest`).

All `pluginConfig` fields are optional. Setting `server_address` to an Istio outbound cluster lets the filter send telemetry directly to a Kubernetes `Service` with no `EnvoyFilter` required.

```yaml
apiVersion: extensions.istio.io/v1alpha1
kind: WasmPlugin
metadata:
  name: trace-filter
  namespace: default
spec:
  url: oci://ghcr.io/brennoo/wasm-filters:latest
  phase: STATS
  pluginConfig:
    server_address: outbound|9000||apiscope.default.svc.cluster.local
    authority: apiscope
    path: /api/telemetry
    trace_sampling_cluster: trace-sampling-manager
    service_mesh: istio
    trace_sampling_enabled: false
```

| Field | Default | Description |
| --- | --- | --- |
| `server_address` | `trace_analyzer` | Envoy cluster name receiving telemetry `POST` requests |
| `authority` | `apiclarity` | `:authority` header for telemetry and sampling calls |
| `path` | `/api/telemetry` | `:path` header for telemetry `POST` requests |
| `trace_sampling_cluster` | `trace-sampling-manager` | Envoy cluster name for `GET /api/hostsToTrace` |
| `service_mesh` | `istio` | Metadata extraction mode (`istio` or `kuma`) |
| `trace_sampling_enabled` | `false` | Enable dynamic sampling (`bool` or `"true"`/`"false"`) |

When using the default `server_address: trace_analyzer`, configure that cluster separately (e.g. via `EnvoyFilter` or `ServiceEntry`).

## Build your own filter

### Requirements

- Go 1.24 or later
- Envoy >= 1.33.0 (Istio >= 1.25.0)

### Build & test

Run unit tests:

```sh
go test ./...
```

Build using Docker:

```sh
make docker_build
```

Build locally with Go 1.24+:

```sh
make build
```

The WASM filter binary is written to `bin/http-trace-filter.wasm`. To update the committed release binary checked by CI:

```sh
make docker_release
```

To build a standalone OCI image containing `/plugin.wasm`:

```sh
docker build --file docker/Dockerfile.build.local --target oci -t <image> .
```

## SDK Information

This project uses `github.com/proxy-wasm/proxy-wasm-go-sdk` which targets the standard Go compiler (Go 1.24+) with WASI reactor support.

- **SDK**: `github.com/proxy-wasm/proxy-wasm-go-sdk`
- **Go Version**: 1.24+
- **Envoy Version**: >= 1.33.0
- **Build Mode**: `GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`

See https://github.com/proxy-wasm/proxy-wasm-go-sdk for more details
