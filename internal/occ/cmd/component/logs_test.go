// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package component

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	obsgen "github.com/openriti-platform/openriti/internal/observer/api/gen"
	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/occ/resources/client/mocks"
	"github.com/openriti-platform/openriti/internal/occ/testutil"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
)

const observerTestURL = "http://observer.test"

// setupLogsConfig sets up a test home with OC config containing a non-expired JWT.
func setupLogsConfig(t *testing.T) {
	t.Helper()
	home := testutil.SetupTestHome(t)
	testutil.WriteOCConfig(t, home, config.StoredConfig{
		CurrentContext: "test",
		ControlPlanes:  []config.ControlPlane{{Name: "cp", URL: "http://mock-api"}},
		Credentials:    []config.Credential{{Name: "cred", Token: testutil.NonExpiredJWT}},
		Contexts:       []config.Context{{Name: "test", ControlPlane: "cp", Credentials: "cred"}},
	})
}

// --- reverseLogs ---

func TestReverseLogs(t *testing.T) {
	tests := []struct {
		name string
		logs []obsgen.LogEntry
		want []string
	}{
		{
			name: "multiple entries",
			logs: []obsgen.LogEntry{
				{Log: "a"},
				{Log: "b"},
				{Log: "c"},
			},
			want: []string{"c", "b", "a"},
		},
		{
			name: "single entry",
			logs: []obsgen.LogEntry{{Log: "only"}},
			want: []string{"only"},
		},
		{
			name: "two entries",
			logs: []obsgen.LogEntry{
				{Log: "first"},
				{Log: "second"},
			},
			want: []string{"second", "first"},
		},
		{
			name: "empty slice",
			logs: []obsgen.LogEntry{},
			want: []string{},
		},
		{
			name: "nil slice",
			logs: nil,
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reverseLogs(tt.logs)
			require.Len(t, tt.logs, len(tt.want))
			for i, w := range tt.want {
				assert.Equal(t, w, tt.logs[i].Log)
			}
		})
	}
}

// --- filterLogsByContainer ---

func TestFilterLogsByContainer(t *testing.T) {
	logs := []obsgen.LogEntry{
		{Log: "m1", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("main")}},
		{Log: "d1", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("daprd")}},
		{Log: "m2", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("main")}},
		{Log: "no-meta"},
		{Log: "no-container", Metadata: &obsgen.LogEntryMetadata{}},
	}

	got := filterLogsByContainer(logs, "main")
	require.Len(t, got, 2)
	assert.Equal(t, "m1", got[0].Log)
	assert.Equal(t, "m2", got[1].Log)
}

func TestPrintLogs_ReleaseLine(t *testing.T) {
	// A component type may name a line's pods any way it likes.
	logs := []obsgen.LogEntry{{Log: "from next", Metadata: &obsgen.LogEntryMetadata{PodName: ptr.To("hello-canary-7d9c8b6f5-abcde")}}}
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, printLogs(logs, LogsParams{Component: "hello", Environment: "development", ReleaseLine: "next"}))
	})
	assert.Contains(t, out, "from next", "the observer already restricted the logs to the line")
}

func TestPrintLogs_MainLineKeyword(t *testing.T) {
	logs := []obsgen.LogEntry{{Log: "from main", Metadata: &obsgen.LogEntryMetadata{PodName: ptr.To("hello-development-1a2b3c4d-6c8d7b5f4-fghij")}}}
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, printLogs(logs, LogsParams{Component: "hello", Environment: "development", ReleaseLine: "main"}))
	})
	assert.Contains(t, out, "from main", "the observer already restricted the logs to the main line")
}

func TestPrintLogs_JSON(t *testing.T) {
	logs := []obsgen.LogEntry{
		{
			Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:04.512Z"), Log: "first line\nsecond line\t\"quoted\" <tag>", Level: ptr.To("INFO"),
			Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("main")},
		},
		{Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:05.087Z"), Log: "sidecar", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("daprd")}},
		{Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:06Z"), Log: "no metadata"},
	}
	for _, container := range []string{"", "main", "missing"} {
		t.Run("container="+container, func(t *testing.T) {
			out := testutil.CaptureStdout(t, func() {
				require.NoError(t, printLogs(logs, LogsParams{Output: logFormatJSON, Container: container}))
			})
			want := logs
			switch container {
			case "main":
				want = logs[:1]
			case "missing":
				require.Empty(t, out)
				return
			}
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			require.Len(t, lines, len(want))
			for i, line := range lines {
				var entry obsgen.LogEntry
				require.NoError(t, json.Unmarshal([]byte(line), &entry))
				assert.Equal(t, want[i], entry)
			}
		})
	}
}

func TestLogs_InvalidOutput(t *testing.T) {
	err := New(nil).Logs(LogsParams{Output: "yaml"})
	assert.EqualError(t, err, `invalid log format "yaml": must be text, json, or 'custom-columns=FIELD,...'`)
}

// --- printLogEntry ---

func TestPrintLogEntry(t *testing.T) {
	t.Run("with container prefixes the container name", func(t *testing.T) {
		out := testutil.CaptureStdout(t, func() {
			printLogEntry(obsgen.LogEntry{
				Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:04.512Z"), Log: "hello",
				Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("daprd")},
			})
		})
		assert.Equal(t, "2026-11-10T08:21:04.512Z [daprd] hello\n", out)
	})

	t.Run("without container omits the prefix", func(t *testing.T) {
		out := testutil.CaptureStdout(t, func() {
			printLogEntry(obsgen.LogEntry{Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:04.512Z"), Log: "hello"})
		})
		assert.Equal(t, "2026-11-10T08:21:04.512Z hello\n", out)
	})
}

// --- findRootEnvironment ---

func makePipeline(paths []gen.PromotionPath) *gen.DeploymentPipeline {
	p := &gen.DeploymentPipeline{
		Metadata: gen.ObjectMeta{Name: "test-pipeline"},
	}
	if paths != nil {
		p.Spec = &gen.DeploymentPipelineSpec{
			PromotionPaths: &paths,
		}
	}
	return p
}

func promotionPath(source string, targets ...string) gen.PromotionPath {
	refs := make([]gen.TargetEnvironmentRef, len(targets))
	for i, t := range targets {
		refs[i] = gen.TargetEnvironmentRef{Name: t}
	}
	pp := gen.PromotionPath{
		TargetEnvironmentRefs: refs,
	}
	pp.SourceEnvironmentRef.Name = source
	return pp
}

func TestFindRootEnvironment(t *testing.T) {
	tests := []struct {
		name     string
		pipeline *gen.DeploymentPipeline
		want     string
		wantErr  bool
	}{
		{
			name: "linear dev->staging->prod",
			pipeline: makePipeline([]gen.PromotionPath{
				promotionPath("dev", "staging"),
				promotionPath("staging", "prod"),
			}),
			want: "dev",
		},
		{
			name: "diamond: dev->staging, dev->qa, staging->prod, qa->prod",
			pipeline: makePipeline([]gen.PromotionPath{
				promotionPath("dev", "staging", "qa"),
				promotionPath("staging", "prod"),
				promotionPath("qa", "prod"),
			}),
			want: "dev",
		},
		{
			name: "single path",
			pipeline: makePipeline([]gen.PromotionPath{
				promotionPath("dev", "prod"),
			}),
			want: "dev",
		},
		{
			name:     "nil spec",
			pipeline: &gen.DeploymentPipeline{Metadata: gen.ObjectMeta{Name: "p"}},
			wantErr:  true,
		},
		{
			name:     "empty promotion paths",
			pipeline: makePipeline([]gen.PromotionPath{}),
			wantErr:  true,
		},
		{
			name: "all sources are also targets",
			pipeline: makePipeline([]gen.PromotionPath{
				promotionPath("a", "b"),
				promotionPath("b", "a"),
			}),
			wantErr: true,
		},
		{
			name: "skips empty source name",
			pipeline: makePipeline([]gen.PromotionPath{
				promotionPath("", "staging"),
				promotionPath("dev", "staging"),
			}),
			want: "dev",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findRootEnvironment(tt.pipeline)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// --- Logs integration tests ---

// setupMockForLogs configures the mock client for the standard Logs resolution chain:
// GetComponent -> GetProjectDeploymentPipeline -> GetEnvironment (for resolve + UID) ->
// GetDataPlane -> GetObservabilityPlane.
func setupMockForLogs(t *testing.T, mc *mocks.MockInterface, observerURL string) {
	t.Helper()
	mc.EXPECT().GetComponent(mock.Anything, "ns", "my-comp").Return(&gen.Component{}, nil)
	mc.EXPECT().GetProjectDeploymentPipeline(mock.Anything, "ns", "my-proj").Return(
		makePipeline([]gen.PromotionPath{promotionPath("dev", "prod")}), nil)

	envUID := "env-uid-123"
	// GetEnvironment is called twice: once in resolveObserverURL and once for UID
	mc.EXPECT().GetEnvironment(mock.Anything, "ns", "dev").Return(&gen.Environment{
		Metadata: gen.ObjectMeta{Uid: &envUID},
		Spec: &gen.EnvironmentSpec{
			DataPlaneRef: &struct {
				Kind gen.EnvironmentSpecDataPlaneRefKind `json:"kind"`
				Name string                              `json:"name"`
			}{Kind: gen.EnvironmentSpecDataPlaneRefKindDataPlane, Name: "my-dp"},
		},
	}, nil)
	mc.EXPECT().GetDataPlane(mock.Anything, "ns", "my-dp").Return(&gen.DataPlane{
		Spec: &gen.DataPlaneSpec{
			ObservabilityPlaneRef: &gen.ObservabilityPlaneRef{
				Kind: gen.ObservabilityPlaneRefKindObservabilityPlane,
				Name: "my-obs",
			},
		},
	}, nil)
	mc.EXPECT().GetObservabilityPlane(mock.Anything, "ns", "my-obs").Return(
		&gen.ObservabilityPlane{Spec: &gen.ObservabilityPlaneSpec{ObserverURL: &observerURL}}, nil)
}

func TestLogs_Success(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	setupMockForLogs(t, mc, observerURL)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, observerURL+"/api/v1/logs/query", r.URL.String())
		return testutil.JSONResp(http.StatusOK, client.LogResponse{
			Logs: []obsgen.LogEntry{
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:00Z"), Log: "app started"},
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:01:00Z"), Log: "request handled"},
			},
		}), nil
	}))

	cp := New(mc)
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, cp.Logs(LogsParams{
			Namespace: "ns", Project: "my-proj", Component: "my-comp",
		}))
	})
	assert.Contains(t, out, "app started")
	assert.Contains(t, out, "request handled")
}

func TestLogs_WithExplicitEnvironment(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetComponent(mock.Anything, "ns", "my-comp").Return(&gen.Component{}, nil)
	// No pipeline lookup when environment is explicit

	envUID := "env-uid-456"
	mc.EXPECT().GetEnvironment(mock.Anything, "ns", "staging").Return(&gen.Environment{
		Metadata: gen.ObjectMeta{Uid: &envUID},
		Spec: &gen.EnvironmentSpec{
			DataPlaneRef: &struct {
				Kind gen.EnvironmentSpecDataPlaneRefKind `json:"kind"`
				Name string                              `json:"name"`
			}{Kind: gen.EnvironmentSpecDataPlaneRefKindDataPlane, Name: "my-dp"},
		},
	}, nil)
	mc.EXPECT().GetDataPlane(mock.Anything, "ns", "my-dp").Return(&gen.DataPlane{
		Spec: &gen.DataPlaneSpec{
			ObservabilityPlaneRef: &gen.ObservabilityPlaneRef{
				Kind: gen.ObservabilityPlaneRefKindObservabilityPlane,
				Name: "my-obs",
			},
		},
	}, nil)
	mc.EXPECT().GetObservabilityPlane(mock.Anything, "ns", "my-obs").Return(
		&gen.ObservabilityPlane{Spec: &gen.ObservabilityPlaneSpec{ObserverURL: &observerURL}}, nil)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testutil.JSONResp(http.StatusOK, client.LogResponse{
			Logs: []obsgen.LogEntry{{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:00Z"), Log: "staging log"}},
		}), nil
	}))

	cp := New(mc)
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, cp.Logs(LogsParams{
			Namespace: "ns", Project: "my-proj", Component: "my-comp", Environment: "staging",
		}))
	})
	assert.Contains(t, out, "staging log")
}

func TestLogs_ComponentNotFound(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetComponent(mock.Anything, "ns", "missing").Return(nil, fmt.Errorf("not found"))

	cp := New(mc)
	err := cp.Logs(LogsParams{Namespace: "ns", Project: "my-proj", Component: "missing"})
	assert.ErrorContains(t, err, "failed to get component")
}

func TestLogs_PipelineError(t *testing.T) {
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetComponent(mock.Anything, "ns", "my-comp").Return(&gen.Component{}, nil)
	mc.EXPECT().GetProjectDeploymentPipeline(mock.Anything, "ns", "my-proj").Return(nil, fmt.Errorf("no pipeline"))

	cp := New(mc)
	err := cp.Logs(LogsParams{Namespace: "ns", Project: "my-proj", Component: "my-comp"})
	assert.ErrorContains(t, err, "failed to get deployment pipeline")
}

func TestLogs_InvalidSince(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetComponent(mock.Anything, "ns", "my-comp").Return(&gen.Component{}, nil)
	mc.EXPECT().GetProjectDeploymentPipeline(mock.Anything, "ns", "my-proj").Return(
		makePipeline([]gen.PromotionPath{promotionPath("dev", "prod")}), nil)

	envUID := "env-uid-789"
	mc.EXPECT().GetEnvironment(mock.Anything, "ns", "dev").Return(&gen.Environment{
		Metadata: gen.ObjectMeta{Uid: &envUID},
		Spec: &gen.EnvironmentSpec{
			DataPlaneRef: &struct {
				Kind gen.EnvironmentSpecDataPlaneRefKind `json:"kind"`
				Name string                              `json:"name"`
			}{Kind: gen.EnvironmentSpecDataPlaneRefKindDataPlane, Name: "my-dp"},
		},
	}, nil)
	mc.EXPECT().GetDataPlane(mock.Anything, "ns", "my-dp").Return(&gen.DataPlane{
		Spec: &gen.DataPlaneSpec{
			ObservabilityPlaneRef: &gen.ObservabilityPlaneRef{
				Kind: gen.ObservabilityPlaneRefKindObservabilityPlane,
				Name: "my-obs",
			},
		},
	}, nil)
	mc.EXPECT().GetObservabilityPlane(mock.Anything, "ns", "my-obs").Return(
		&gen.ObservabilityPlane{Spec: &gen.ObservabilityPlaneSpec{ObserverURL: &observerURL}}, nil)

	cp := New(mc)
	err := cp.Logs(LogsParams{
		Namespace: "ns", Project: "my-proj", Component: "my-comp", Since: "notaduration",
	})
	assert.ErrorContains(t, err, "invalid duration format")
}

func TestLogs_CredentialError(t *testing.T) {
	// Config with no credentials
	home := testutil.SetupTestHome(t)
	testutil.WriteOCConfig(t, home, config.StoredConfig{
		CurrentContext: "test",
		ControlPlanes:  []config.ControlPlane{{Name: "cp", URL: "http://mock-api"}},
		Contexts:       []config.Context{{Name: "test", ControlPlane: "cp"}}, // no credentials ref
	})

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	mc.EXPECT().GetComponent(mock.Anything, "ns", "my-comp").Return(&gen.Component{}, nil)
	mc.EXPECT().GetProjectDeploymentPipeline(mock.Anything, "ns", "my-proj").Return(
		makePipeline([]gen.PromotionPath{promotionPath("dev", "prod")}), nil)

	envUID := "env-uid-abc"
	mc.EXPECT().GetEnvironment(mock.Anything, "ns", "dev").Return(&gen.Environment{
		Metadata: gen.ObjectMeta{Uid: &envUID},
		Spec: &gen.EnvironmentSpec{
			DataPlaneRef: &struct {
				Kind gen.EnvironmentSpecDataPlaneRefKind `json:"kind"`
				Name string                              `json:"name"`
			}{Kind: gen.EnvironmentSpecDataPlaneRefKindDataPlane, Name: "my-dp"},
		},
	}, nil)
	mc.EXPECT().GetDataPlane(mock.Anything, "ns", "my-dp").Return(&gen.DataPlane{
		Spec: &gen.DataPlaneSpec{
			ObservabilityPlaneRef: &gen.ObservabilityPlaneRef{
				Kind: gen.ObservabilityPlaneRefKindObservabilityPlane,
				Name: "my-obs",
			},
		},
	}, nil)
	mc.EXPECT().GetObservabilityPlane(mock.Anything, "ns", "my-obs").Return(
		&gen.ObservabilityPlane{Spec: &gen.ObservabilityPlaneSpec{ObserverURL: &observerURL}}, nil)

	cp := New(mc)
	err := cp.Logs(LogsParams{Namespace: "ns", Project: "my-proj", Component: "my-comp"})
	assert.ErrorContains(t, err, "failed to get credentials")
}

func TestLogs_ObserverAPIError(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	setupMockForLogs(t, mc, observerURL)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testutil.JSONResp(http.StatusInternalServerError, map[string]string{"error": "internal"}), nil
	}))

	cp := New(mc)
	err := cp.Logs(LogsParams{Namespace: "ns", Project: "my-proj", Component: "my-comp"})
	assert.ErrorContains(t, err, "observer query failed")
}

func TestLogs_WithTail(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	setupMockForLogs(t, mc, observerURL)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		// Verify the request body has desc sort order for tail
		var body map[string]any
		err := json.NewDecoder(r.Body).Decode(&body)
		require.NoError(t, err)
		assert.Equal(t, "desc", body["sortOrder"])
		return testutil.JSONResp(http.StatusOK, client.LogResponse{
			Logs: []obsgen.LogEntry{
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:01:00Z"), Log: "third"},
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:30Z"), Log: "second"},
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:00Z"), Log: "first"},
			},
		}), nil
	}))

	cp := New(mc)
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, cp.Logs(LogsParams{
			Namespace: "ns", Project: "my-proj", Component: "my-comp", Tail: 3,
		}))
	})
	// With tail, logs are reversed for chronological display
	assert.Contains(t, out, "first")
	assert.Contains(t, out, "second")
	assert.Contains(t, out, "third")
}

func TestLogs_WithContainerFilter(t *testing.T) {
	setupLogsConfig(t)

	observerURL := observerTestURL
	mc := mocks.NewMockInterface(t)
	setupMockForLogs(t, mc, observerURL)

	testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testutil.JSONResp(http.StatusOK, client.LogResponse{
			Logs: []obsgen.LogEntry{
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:00Z"), Log: "main log", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("main")}},
				{Timestamp: parseLogTimestamp(t, "2026-01-01T00:00:01Z"), Log: "daprd log", Metadata: &obsgen.LogEntryMetadata{ContainerName: ptr.To("daprd")}},
			},
		}), nil
	}))

	cp := New(mc)
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, cp.Logs(LogsParams{
			Namespace: "ns", Project: "my-proj", Component: "my-comp", Container: "daprd",
		}))
	})
	// Only the requested container's logs appear, prefixed with the container name.
	assert.Contains(t, out, "[daprd] daprd log")
	assert.NotContains(t, out, "main log")
}

// --- followLogs ---

func TestFollowLogs_Formats(t *testing.T) {
	for _, format := range []string{logFormatJSON, "custom-columns=timestamp,level,log"} {
		t.Run(format, func(t *testing.T) {
			setupLogsConfig(t)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			logs := []obsgen.LogEntry{
				{Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:04.512Z"), Log: "initial log", Level: ptr.To("INFO")},
				{Timestamp: parseLogTimestamp(t, "2026-11-10T08:21:05.087Z"), Log: "new log", Level: ptr.To("WARN")},
			}
			requests := 0
			testutil.SetTransport(t, testutil.RoundTripFunc(func(_ *http.Request) (*http.Response, error) {
				requests++
				if requests == 2 {
					cancel()
				}
				return testutil.JSONResp(http.StatusOK, client.LogResponse{Logs: logs[requests-1 : requests]}), nil
			}))
			out := testutil.CaptureStdout(t, func() {
				require.NoError(t, New(nil).followLogs(ctx, observerTestURL, "token", "env-uid", LogsParams{
					Output: format,
				}, time.Now().Add(-time.Hour), time.Now()))
			})
			require.Equal(t, 2, requests)
			if format != logFormatJSON {
				assert.Equal(t, "2026-11-10T08:21:04.512Z\tINFO\tinitial log\n2026-11-10T08:21:05.087Z\tWARN\tnew log\n", out)
				return
			}
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			require.Len(t, lines, len(logs), "stdout should contain only JSON log entries")
			for i, line := range lines {
				var entry obsgen.LogEntry
				require.NoError(t, json.Unmarshal([]byte(line), &entry))
				assert.Equal(t, logs[i], entry)
			}
		})
	}
}

// TestFollowLogs_PrintsSubSecondLogOnce guards the follow poll against re-reading the
// line it printed last: it resumes 1ms past that line, a step that is lost unless the
// query bounds keep sub-second precision.
func TestFollowLogs_PrintsSubSecondLogOnce(t *testing.T) {
	setupLogsConfig(t)

	// A single stored line at .300 of the previous second, inside the initial window.
	logAt := time.Now().Add(-time.Second).Truncate(time.Second).Add(300 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	requests := 0
	var pollStart time.Time
	testutil.SetTransport(t, testutil.RoundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body struct {
			StartTime string `json:"startTime"`
			EndTime   string `json:"endTime"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		start, err := time.Parse(time.RFC3339, body.StartTime)
		if err != nil {
			return nil, err
		}
		end, err := time.Parse(time.RFC3339, body.EndTime)
		if err != nil {
			return nil, err
		}

		requests++
		if requests == 2 {
			// One follow poll is enough to show a repeat; stop well before the next tick.
			pollStart = start
			time.AfterFunc(100*time.Millisecond, cancel)
		}

		// Like a logs backend, return the stored line when it lies within [start, end].
		var logs []obsgen.LogEntry
		if !logAt.Before(start) && !logAt.After(end) {
			logs = append(logs, obsgen.LogEntry{Timestamp: logAt.UTC(), Log: "request handled"})
		}
		return testutil.JSONResp(http.StatusOK, client.LogResponse{Logs: logs}), nil
	}))

	cp := New(nil)
	out := testutil.CaptureStdout(t, func() {
		require.NoError(t, cp.followLogs(ctx, observerTestURL, "token", "env-uid-123", LogsParams{
			Namespace: "ns", Project: "my-proj", Component: "my-comp",
		}, logAt.Add(-time.Hour), time.Now()))
	})

	require.Equal(t, 2, requests, "expected the initial fetch and one follow poll")
	assert.True(t, pollStart.After(logAt), "follow poll must resume after the last printed line, got start %s", pollStart)
	assert.Equal(t, 1, strings.Count(out, "request handled"), "line printed more than once:\n%s", out)
}

func parseLogTimestamp(t *testing.T, value string) time.Time {
	t.Helper()
	timestamp, err := time.Parse(time.RFC3339Nano, value)
	require.NoError(t, err)
	return timestamp
}
