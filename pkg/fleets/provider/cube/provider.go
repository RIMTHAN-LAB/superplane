// Package cubeprovider provisions ephemeral runners as CubeSandbox microVMs.
//
// A Cube sandbox restores from a template snapshot, so the template's main
// process starts before per-runner values exist. Create therefore starts the
// runner from the template image through envd, as cloud-init runs user data.
// The registration token goes to envd as a process environment variable, not
// as a command argument.
package cubeprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	cubesandbox "github.com/tencentcloud/CubeSandbox/sdk/go"

	"github.com/superplanehq/superplane/pkg/fleets/provider"
)

const (
	managerLabel = "superplane.fleet-manager-id"
	fleetLabel   = "superplane.fleet-id"
	runnerLabel  = "superplane.runner-id"

	startupTimeout   = 2 * time.Minute
	cleanupTimeout   = 30 * time.Second
	maxStartupOutput = 2048
)

// startRunner starts the runner in the background as the image's node user
// and fails when the runner exits during the first two seconds.
const startRunner = `set -euo pipefail
log=/var/log/superplane-runner.log
install -m 0640 -o node -g node /dev/null "$log"
HOME=/home/node USER=node setsid nohup setpriv --reuid=node --regid=node --init-groups \
  /usr/local/bin/runner >>"$log" 2>&1 </dev/null &
pid=$!
sleep 2
if ! kill -0 "$pid" 2>/dev/null; then
  echo "SuperPlane runner exited during startup" >&2
  tail -n 50 "$log" >&2 || true
  exit 1
fi
`

type Config struct {
	APIURL         string
	APIKey         string
	ProxyNodeIP    string
	ProxyPort      int
	RequestTimeout time.Duration
	FleetManagerID string
	TemplateID     string
	// RunnerAPIURL replaces the Runner API URL when the default URL is not
	// reachable from inside the microVM.
	RunnerAPIURL string
	// AllowOut limits sandbox egress to these hosts and CIDRs when it is set.
	AllowOut []string
}

type Provider struct {
	config Config
	client *cubesandbox.Client
	http   http.Client
}

var _ provider.Provider = (*Provider)(nil)

func New(config Config) (*Provider, error) {
	config.APIURL = strings.TrimRight(strings.TrimSpace(config.APIURL), "/")
	endpoint, err := url.Parse(config.APIURL)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("Cube API URL must be an HTTP or HTTPS URL without credentials, query, or fragment")
	}
	config.APIKey = strings.TrimSpace(config.APIKey)
	client := cubesandbox.NewClient(cubesandbox.Config{
		APIURL:         config.APIURL,
		APIKey:         config.APIKey,
		ProxyNodeIP:    config.ProxyNodeIP,
		ProxyPortHTTP:  config.ProxyPort,
		RequestTimeout: config.RequestTimeout,
	})
	// Keep the API key on the configured CubeAPI endpoint.
	httpClient := http.Client{
		Timeout: config.RequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Provider{config: config, client: client, http: httpClient}, nil
}

func (p *Provider) Name() string {
	return "cube"
}

func (p *Provider) BuildBootstrap(request provider.RunnerBootstrap) ([]byte, error) {
	if p.config.RunnerAPIURL != "" {
		request.RunnerAPIURL = p.config.RunnerAPIURL
	}
	if strings.TrimSpace(request.RunnerAPIURL) == "" {
		return nil, errors.New("runner API URL is required")
	}
	if strings.TrimSpace(request.RegistrationToken) == "" {
		return nil, errors.New("runner registration token is required")
	}
	tags, err := provider.FormatRunnerTags(request.Tags)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{
		"RUNNER_API_URL":            request.RunnerAPIURL,
		"RUNNER_REGISTRATION_TOKEN": request.RegistrationToken,
		"RUNNER_TAGS":               tags,
	})
}

func (p *Provider) Create(ctx context.Context, request provider.CreateRequest) (provider.Resource, error) {
	var environment map[string]string
	if err := json.Unmarshal(request.Bootstrap, &environment); err != nil {
		return provider.Resource{}, errors.New("invalid Cube runner bootstrap")
	}

	// Runners can work for hours without CubeAPI traffic. The reconciler
	// deletes each sandbox, so Cube must not reclaim it as idle.
	timeout := cubesandbox.NeverTimeout
	options := cubesandbox.CreateOptions{
		TemplateID: p.config.TemplateID,
		Timeout:    &timeout,
		Metadata: map[string]string{
			managerLabel: p.config.FleetManagerID,
			fleetLabel:   request.FleetID,
			runnerLabel:  request.RunnerID,
		},
	}
	if len(p.config.AllowOut) > 0 {
		internetAccess := false
		options.AllowInternetAccess = &internetAccess
		options.Network.AllowOut = p.config.AllowOut
	}
	sandbox, err := p.client.Create(ctx, options)
	if err != nil {
		return provider.Resource{}, fmt.Errorf("create Cube sandbox: %w", err)
	}
	if sandbox.SandboxID == "" {
		return provider.Resource{}, errors.New("Cube create response has no sandbox ID")
	}

	if err := p.startRunner(ctx, sandbox, environment); err != nil {
		// Without a runner, the sandbox stays idle until the reconciler finds it.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		if deleteErr := p.delete(cleanupCtx, sandbox.SandboxID); deleteErr != nil {
			return provider.Resource{}, errors.Join(err, deleteErr)
		}
		return provider.Resource{}, err
	}
	return provider.Resource{
		ID: sandbox.SandboxID, RunnerID: request.RunnerID, FleetID: request.FleetID,
		State: "running", CreatedAt: time.Now().UTC(),
	}, nil
}

func (p *Provider) startRunner(ctx context.Context, sandbox *cubesandbox.Sandbox, environment map[string]string) error {
	result, err := sandbox.Commands().Run(ctx, startRunner, cubesandbox.CommandOptions{
		Timeout: startupTimeout,
		Envs:    environment,
	})
	if err != nil {
		return fmt.Errorf("start runner in Cube sandbox: %w", err)
	}
	if result.ExitCode != 0 {
		output := strings.TrimSpace(result.Stderr)
		output = output[max(0, len(output)-maxStartupOutput):]
		return fmt.Errorf("runner startup in Cube sandbox exited with code %d: %s", result.ExitCode, output)
	}
	return nil
}

func (p *Provider) List(ctx context.Context, fleetID string) ([]provider.Resource, error) {
	sandboxes, err := p.client.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Cube sandboxes: %w", err)
	}
	var resources []provider.Resource
	for _, item := range sandboxes {
		runnerID := item.Metadata[runnerLabel]
		if item.Metadata[managerLabel] != p.config.FleetManagerID ||
			item.Metadata[fleetLabel] != fleetID || runnerID == "" || item.SandboxID == "" {
			continue
		}
		resources = append(resources, provider.Resource{
			ID: item.SandboxID, RunnerID: runnerID, FleetID: fleetID,
			State: item.State, CreatedAt: item.StartedAt,
		})
	}
	return resources, nil
}

func (p *Provider) Delete(ctx context.Context, resource provider.Resource) error {
	if resource.ID == "" {
		return errors.New("Cube sandbox ID is required for deletion")
	}
	return p.delete(ctx, resource.ID)
}

// delete calls CubeAPI directly. The SDK's Kill needs a connected sandbox, and
// Cube refuses to connect to a sandbox whose main process has exited.
func (p *Provider) delete(ctx context.Context, sandboxID string) error {
	request, err := http.NewRequestWithContext(
		ctx, http.MethodDelete, p.config.APIURL+"/sandboxes/"+url.PathEscape(sandboxID), nil,
	)
	if err != nil {
		return err
	}
	if p.config.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	}
	response, err := p.http.Do(request)
	if err != nil {
		return fmt.Errorf("delete Cube sandbox: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	}
	return fmt.Errorf("delete Cube sandbox: CubeAPI returned HTTP %d", response.StatusCode)
}
