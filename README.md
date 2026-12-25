# Trace Exporter
## _APIClarity Envoy wasm filter_

Envoy wasm filter that can export http traffic from envoy proxy to any desired backend for analysis.

The exports are a `POST` request to `/api/telemetry` (`Content-Type: application/json`), in the format:
```go
type (
	Telemetry struct {
		DestinationAddress   string    `json:"destinationAddress,omitempty"`
		DestinationNamespace string    `json:"destinationNamespace,omitempty"`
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
		TruncatedBody bool      `json:"TruncatedBody,omitempty"`
		Body          string    `json:"body,omitempty"` // base64-encoded
		Headers       []*Header `json:"headers"`
		Version       string    `json:"version,omitempty"`
		Time          int64     `json:"time,omitempty"` // Unix timestamp in milliseconds
	}

	Header struct {
		Key   string `json:"key,omitempty"`
		Value string `json:"value,omitempty"`
	}
)
```
## Configure

In order to set the backend address (where the traces will be sent to) you need to define the following environment variables:
```sh
    WASM_FILTER_TRACE_BACKEND_ADDRESS
    WASM_FILTER_TRACE_BACKEND_PORT

```

### Deploy the filter

> **Note:** The Go 1.24 `.wasm` binary (~2.9 MB) exceeds Kubernetes' 1 MiB ConfigMap limit, so `deploy.sh` (which uses `kubectl create configmap`) cannot load it directly into a ConfigMap. Distribute the binary via an Istio `WasmPlugin` (OCI image or HTTP URL) or a volume/initContainer instead.

#### Quickstart with Istio `WasmPlugin` (OCI)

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
    service_mesh: istio
    trace_sampling_enabled: "false"
```

The `trace_analyzer` cluster (and `trace-sampling-manager` if `trace_sampling_enabled` is `"true"`) still needs to be configured, e.g. via an `EnvoyFilter` or `ServiceEntry`. If the GHCR package is private, also set `imagePullSecret`.

```sh
./deploy.sh <list of namespaces seperated by space>
```

This will deploy the filter to all the deployments in the provided namespaces.

This will also create a configmap containing the wasm filter in each namespace, called wasm-filter.  
If you would like to change the name of the configmap, you can set the environment variable WASM_FILTER_CONFIG_MAP_NAME

You might need to restart your pods in order for the filter to be deployed.  
After that you are good to go! 

## Build and deploy your own filter

### Requirements

- Go 1.24 or later
- Envoy >= 1.33.0

### Building the filter

You can build the filter using docker

```sh
make docker_build
```

If you want to build the filter without using docker, you need to have Go 1.24+ installed.

```sh
make build
```

The wasm filter binary will be in `bin/http-trace-filter.wasm`

Set the binary path via environment variable

```sh
export WASM_FILTER_BINARY_PATH=bin/http-trace-filter.wasm
```

Then you can run the deploy script.

## SDK Information

This project uses `github.com/proxy-wasm/proxy-wasm-go-sdk` which targets the standard Go compiler (Go 1.24+) with WASI reactor support.

- **SDK**: `github.com/proxy-wasm/proxy-wasm-go-sdk`
- **Go Version**: 1.24+
- **Envoy Version**: >= 1.33.0
- **Build Mode**: `GOOS=wasip1 GOARCH=wasm -buildmode=c-shared`

See https://github.com/proxy-wasm/proxy-wasm-go-sdk for more details

