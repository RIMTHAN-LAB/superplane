package cubeprovider

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/superplanehq/superplane/pkg/fleets/provider"
)

func TestCreateStartsRunnerWithTokenOnlyInProcessEnvironment(t *testing.T) {
	cube := newFakeCube(t, 0, "")
	p := testProvider(t, cube.server, []string{"superplane.example"})
	bootstrap, err := p.BuildBootstrap(provider.RunnerBootstrap{
		RunnerAPIURL:      "http://app:8000",
		RegistrationToken: "registration-token",
		Tags:              map[string]string{"fleet_manager_id": "manager-1"},
	})
	require.NoError(t, err)

	resource, err := p.Create(t.Context(), provider.CreateRequest{
		FleetID: "fleet-1", RunnerID: "runner-1", Bootstrap: bootstrap,
	})
	require.NoError(t, err)
	assert.Equal(t, "sbx-1", resource.ID)
	assert.Equal(t, "runner-1", resource.RunnerID)

	cube.mu.Lock()
	defer cube.mu.Unlock()
	assert.Equal(t, map[string]any{
		"templateID":          "tpl-runner",
		"timeout":             float64(-1),
		"allowInternetAccess": false,
		"network":             map[string]any{"allowOut": []any{"superplane.example"}},
		"metadata": map[string]any{
			"superplane.fleet-manager-id": "manager-1",
			"superplane.fleet-id":         "fleet-1",
			"superplane.runner-id":        "runner-1",
		},
	}, cube.created)
	require.Len(t, cube.processes, 1)
	process := cube.processes[0]
	assert.Equal(t, map[string]string{
		"RUNNER_API_URL":            "https://superplane.example",
		"RUNNER_REGISTRATION_TOKEN": "registration-token",
		"RUNNER_TAGS":               "fleet_manager_id=manager-1",
	}, process.Envs)
	assert.Equal(t, []string{"-l", "-c", startRunner}, process.Args)

	command := exec.Command("bash", "-n")
	command.Stdin = strings.NewReader(process.Args[len(process.Args)-1])
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
}

func TestCreateDeletesSandboxWhenRunnerExitsDuringStartup(t *testing.T) {
	cube := newFakeCube(t, 1, "SuperPlane runner exited during startup\nregistration rejected")
	p := testProvider(t, cube.server, nil)
	bootstrap, err := p.BuildBootstrap(provider.RunnerBootstrap{
		RunnerAPIURL: "https://superplane.example", RegistrationToken: "registration-token",
	})
	require.NoError(t, err)

	_, err = p.Create(t.Context(), provider.CreateRequest{FleetID: "fleet-1", RunnerID: "runner-1", Bootstrap: bootstrap})
	require.ErrorContains(t, err, "registration rejected")
	assert.NotContains(t, err.Error(), "registration-token")
	cube.mu.Lock()
	defer cube.mu.Unlock()
	assert.Equal(t, []string{"/sandboxes/sbx-1"}, cube.deleted)
	assert.NotContains(t, cube.created, "allowInternetAccess")
}

func TestListReturnsOnlyThisManagersRunnersInTheFleet(t *testing.T) {
	started := time.Now().UTC().Truncate(time.Second)
	sandboxes := []map[string]any{
		{"sandboxID": "sbx-1", "state": "running", "startedAt": started, "metadata": map[string]string{
			managerLabel: "manager-1", fleetLabel: "fleet-1", runnerLabel: "runner-1",
		}},
		{"sandboxID": "sbx-other-manager", "state": "running", "metadata": map[string]string{
			managerLabel: "manager-2", fleetLabel: "fleet-1", runnerLabel: "runner-2",
		}},
		{"sandboxID": "sbx-other-fleet", "state": "running", "metadata": map[string]string{
			managerLabel: "manager-1", fleetLabel: "fleet-2", runnerLabel: "runner-3",
		}},
		{"sandboxID": "sbx-unmanaged", "state": "running"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET /sandboxes", r.Method+" "+r.URL.Path)
		assert.NoError(t, json.NewEncoder(w).Encode(sandboxes))
	}))
	defer server.Close()

	resources, err := testProvider(t, server, nil).List(t.Context(), "fleet-1")
	require.NoError(t, err)
	assert.Equal(t, []provider.Resource{
		{ID: "sbx-1", RunnerID: "runner-1", FleetID: "fleet-1", State: "running", CreatedAt: started},
	}, resources)
}

func TestDeleteAcceptsMissingSandboxAndReportsServerErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodDelete, r.Method)
		assert.Equal(t, "Bearer cube-key", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/sandboxes/sbx-missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	p := testProvider(t, server, nil)
	require.NoError(t, p.Delete(t.Context(), provider.Resource{ID: "sbx-missing"}))
	require.ErrorContains(t, p.Delete(t.Context(), provider.Resource{ID: "sbx-broken"}), "HTTP 500")
}

func TestNewRejectsUnsafeAPIURL(t *testing.T) {
	for _, apiURL := range []string{"", "file:///tmp/cube", "http://user:pass@cube:3000", "http://cube:3000?x=1"} {
		_, err := New(Config{APIURL: apiURL})
		assert.Error(t, err, apiURL)
	}
}

type startedProcess struct {
	Args []string          `json:"args"`
	Envs map[string]string `json:"envs"`
}

// fakeCube serves CubeAPI and the envd process RPC on one address. The SDK
// dials ProxyNodeIP for envd and routes by the Host header.
type fakeCube struct {
	server    *httptest.Server
	mu        sync.Mutex
	created   map[string]any
	processes []startedProcess
	deleted   []string
}

func newFakeCube(t *testing.T, exitCode int, stderr string) *fakeCube {
	t.Helper()
	cube := &fakeCube{}
	cube.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cube.mu.Lock()
		defer cube.mu.Unlock()
		switch {
		case strings.HasPrefix(r.Host, "49983-sbx-1.") && r.URL.Path == "/process.Process/Start":
			body, err := io.ReadAll(r.Body)
			if !assert.NoError(t, err) || !assert.Greater(t, len(body), 5) {
				return
			}
			var request struct {
				Process startedProcess `json:"process"`
			}
			assert.NoError(t, json.Unmarshal(body[5:], &request))
			cube.processes = append(cube.processes, request.Process)
			w.Header().Set("Content-Type", "application/connect+json")
			writeConnectMessage(w, 0, map[string]any{"event": map[string]any{"start": map[string]any{"pid": 7}}})
			if stderr != "" {
				writeConnectMessage(w, 0, map[string]any{"event": map[string]any{
					"data": map[string]any{"stderr": base64.StdEncoding.EncodeToString([]byte(stderr))},
				}})
			}
			writeConnectMessage(w, 0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": exitCode}}})
			writeConnectMessage(w, 2, map[string]any{})
		case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&cube.created))
			_, _ = io.WriteString(w, `{"sandboxID":"sbx-1","templateID":"tpl-runner","domain":"cube.test"}`)
		case r.Method == http.MethodDelete:
			cube.deleted = append(cube.deleted, r.URL.Path)
		default:
			t.Errorf("unexpected request %s %s %s", r.Host, r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(cube.server.Close)
	return cube
}

func writeConnectMessage(w io.Writer, flags byte, message any) {
	payload, _ := json.Marshal(message)
	header := []byte{flags, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(header[1:], uint32(len(payload)))
	_, _ = w.Write(append(header, payload...))
}

func testProvider(t *testing.T, server *httptest.Server, allowOut []string) *Provider {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	require.NoError(t, err)
	proxyPort, err := strconv.Atoi(port)
	require.NoError(t, err)
	p, err := New(Config{
		APIURL: server.URL, APIKey: "cube-key", ProxyNodeIP: host, ProxyPort: proxyPort,
		RequestTimeout: 5 * time.Second, FleetManagerID: "manager-1", TemplateID: "tpl-runner",
		RunnerAPIURL: "https://superplane.example", AllowOut: allowOut,
	})
	require.NoError(t, err)
	return p
}
