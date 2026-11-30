//go:build linux || darwin

package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/layercache/layercache/internal/access"
	"github.com/layercache/layercache/internal/artifact"
	"github.com/layercache/layercache/internal/compatibility"
	"github.com/layercache/layercache/internal/config"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

type storageTelemetryRequest struct {
	method, route, integration, reason string
	status                             int64
}

func storageTelemetryAttributes(attributes []*common.KeyValue) (request storageTelemetryRequest) {
	for _, attr := range attributes {
		switch attr.Key {
		case "http.request.method":
			request.method = attr.Value.GetStringValue()
		case "http.route":
			request.route = attr.Value.GetStringValue()
		case "layercache.integration":
			request.integration = attr.Value.GetStringValue()
		case "layercache.storage_denial_reason":
			request.reason = attr.Value.GetStringValue()
		case "http.response.status_code":
			request.status = attr.Value.GetIntValue()
		}
	}
	return request
}

// Remove the host probe after the first chunk so admission passes and the
// next read hits the streaming guard without consuming physical disk space.
type probeRemovingReader struct {
	io.Reader
	probe string
}

func (reader *probeRemovingReader) Read(buffer []byte) (int, error) {
	count, err := reader.Reader.Read(buffer)
	if reader.probe != "" {
		if removeErr := os.Remove(reader.probe); removeErr != nil {
			return 0, removeErr
		}
		reader.probe = ""
	}
	return count, err
}

func TestProjectGatewayExportsBoundedStorageDenials(t *testing.T) {
	var mu sync.Mutex
	var exported bytes.Buffer
	spans := map[storageTelemetryRequest]int64{}
	requests := map[storageTelemetryRequest]int64{}
	collector := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read OTLP request: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = exported.Write(body)
		switch request.URL.Path {
		case "/v1/traces":
			var traces collectortrace.ExportTraceServiceRequest
			if err := proto.Unmarshal(body, &traces); err != nil {
				t.Errorf("decode OTLP traces: %v", err)
			}
			for _, resource := range traces.ResourceSpans {
				for _, scope := range resource.ScopeSpans {
					for _, span := range scope.Spans {
						spans[storageTelemetryAttributes(span.Attributes)]++
					}
				}
			}
		case "/v1/metrics":
			var metrics collectormetrics.ExportMetricsServiceRequest
			if err := proto.Unmarshal(body, &metrics); err != nil {
				t.Errorf("decode OTLP metrics: %v", err)
			}
			for _, resource := range metrics.ResourceMetrics {
				for _, scope := range resource.ScopeMetrics {
					for _, instrument := range scope.Metrics {
						if instrument.Name != "layercache.http.server.requests" {
							continue
						}
						for _, point := range instrument.GetSum().GetDataPoints() {
							requests[storageTelemetryAttributes(point.Attributes)] += point.GetAsInt()
						}
					}
				}
			}
		}
		writer.Header().Set("Content-Type", "application/x-protobuf")
		writer.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()
	t.Setenv("OTEL_SDK_DISABLED", "false")
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "600000")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "")
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "")
	for _, signal := range []string{"TRACES", "METRICS"} {
		t.Setenv("OTEL_"+signal+"_EXPORTER", "otlp")
		t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT", "")
		t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_HEADERS", "")
		t.Setenv("OTEL_EXPORTER_OTLP_"+signal+"_COMPRESSION", "")
	}

	ctx := context.Background()
	cfg := gatewayTestConfig(t, "alpha")
	cfg.MaxBytes = 1024
	gateway, err := NewProjectGateway(ctx, ProjectGatewayConfig{
		Origin: "https://cache.example", Projects: map[string]config.Config{"alpha": cfg},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if !gateway.closed {
			_ = gateway.Close()
		}
	}()
	store := gateway.projects[cfg.ProjectID].store
	entry, _, err := store.Put(ctx, artifact.Key{
		Integration: "turbo", Project: cfg.ProjectID, Compatibility: "linux-amd64-schema1", Native: "pinned",
	}, artifact.Metadata{}, strings.NewReader(strings.Repeat("a", int(cfg.MaxBytes))))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Pin(ctx, "test-pin", artifact.Pin{Owner: "active", Key: entry.Key, Digest: entry.Digest, Size: entry.Size}); err != nil {
		t.Fatal(err)
	}
	auth := "Bearer " + gatewayToken(t, cfg, "github:alice", "turbo", access.CapabilityWrite)
	const targetSecret = "private-artifact-key"
	const querySecret = "private-query-value"
	const bodySecret = "private-report-body"
	const probeSecret = "private-probe-directory"
	pool := t.TempDir()
	streamProbe := t.TempDir()

	tests := []struct {
		pool         StoragePoolConfig
		target, body string
		removeProbe  string
		want         storageTelemetryRequest
	}{
		{
			pool:   StoragePoolConfig{Path: pool, MinFreeBytes: 1 << 62},
			target: "/v8/artifacts/" + targetSecret + "?value=" + querySecret,
			body:   bodySecret,
			want:   storageTelemetryRequest{"PUT", "/v8/artifacts/{hash}", "turbo", "pool_reserve", 507},
		},
		{
			pool:   StoragePoolConfig{Path: pool, HostPath: pool, HostMinFreeBytes: 1 << 62},
			target: "/v1/reports/turbo?value=" + querySecret,
			body:   bodySecret,
			want:   storageTelemetryRequest{"POST", "POST /v1/reports/turbo", "turbo", "host_reserve", 507},
		},
		{
			pool:   StoragePoolConfig{Path: pool, HostPath: filepath.Join(pool, probeSecret)},
			target: "/v8/artifacts/" + targetSecret + "/transfers/upload",
			body:   bodySecret,
			want:   storageTelemetryRequest{"POST", "POST /v8/artifacts/{hash}/transfers/upload", "turbo", "probe_failed", 507},
		},
		{
			pool:   StoragePoolConfig{Path: filepath.Join(pool, probeSecret)},
			target: "/unknown//" + targetSecret,
			body:   bodySecret,
			want:   storageTelemetryRequest{"PUT", "unmatched", "control", "probe_failed", 507},
		},
		{
			pool:        StoragePoolConfig{Path: pool, HostPath: streamProbe},
			target:      "/v8/artifacts/" + targetSecret,
			body:        bodySecret,
			removeProbe: streamProbe,
			want:        storageTelemetryRequest{"PUT", "/v8/artifacts/{hash}", "turbo", "probe_failed", 507},
		},
		{
			target: "/v8/artifacts/" + targetSecret,
			body:   bodySecret,
			want:   storageTelemetryRequest{"PUT", "/v8/artifacts/{hash}", "turbo", "project_quota", 507},
		},
		{
			target: "/v8/artifacts/" + targetSecret,
			want:   storageTelemetryRequest{"GET", "/v8/artifacts/{hash}", "turbo", "", 404},
		},
	}
	for _, test := range tests {
		gateway.pool = test.pool
		var body io.Reader = strings.NewReader(test.body)
		if test.removeProbe != "" {
			body = &probeRemovingReader{Reader: body, probe: test.removeProbe}
		}
		request := httptest.NewRequest(test.want.method, test.target, body)
		request.Header.Set("Authorization", auth)
		request.Header.Set(compatibility.Header, "linux-amd64-schema1")
		response := httptest.NewRecorder()
		gateway.ServeHTTP(response, request)
		if response.Code != int(test.want.status) {
			t.Fatalf("%s %s status = %d, want %d", test.want.method, test.want.route, response.Code, test.want.status)
		}
	}
	if err := gateway.Close(); err != nil {
		t.Fatalf("flush gateway telemetry: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, test := range tests {
		if spans[test.want] != 1 || requests[test.want] != 1 {
			t.Errorf("%+v exported %d spans, %d request counts", test.want, spans[test.want], requests[test.want])
		}
	}
	if len(spans) != len(tests) || len(requests) != len(tests) {
		t.Fatalf("unexpected telemetry series: %d spans, %d request counts", len(spans), len(requests))
	}
	for _, secret := range []string{targetSecret, querySecret, bodySecret, probeSecret, auth, cfg.ProjectID} {
		if bytes.Contains(exported.Bytes(), []byte(secret)) {
			t.Fatal("export included private request or configuration data")
		}
	}
}
