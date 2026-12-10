package cliproxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/superplanehq/superplane/pkg/configuration"
	"github.com/superplanehq/superplane/pkg/core"
	"github.com/superplanehq/superplane/pkg/registry"
)

func init() {
	registry.RegisterIntegration("cliproxy", &CLIProxy{})
}

const (
	StrategyFillFirst = "fillFirst"
	StrategySpread    = "spread"

	strategyPath = "/v0/management/openbot-pool/strategy"
)

type CLIProxy struct{}

func (c *CLIProxy) Name() string { return "cliproxy" }

func (c *CLIProxy) Label() string { return "CLIProxyAPI" }

func (c *CLIProxy) Icon() string { return "shuffle" }

func (c *CLIProxy) Description() string {
	return "Share Codex and Claude subscription accounts through a CLIProxyAPI proxy"
}

func (c *CLIProxy) Instructions() string {
	return `Connect a [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) proxy that runs the openbot-pool scheduler plugin.

- **Management URL**: the proxy address, such as ` + "`https://proxy.example.com`" + `.
- **Management key**: the proxy's management secret (` + "`remote-management.secret-key`" + `).
- **Strategy**: **Fill first** uses one account until it is near its limit, then the next one. **Spread** shares the load across accounts.

Add and sign in accounts in the proxy itself. To send agents through the proxy, set its address as the **Base URL** of the OpenAI or Claude integration.`
}

func (c *CLIProxy) Configuration() []configuration.Field {
	return []configuration.Field{
		{
			Name:        "managementURL",
			Label:       "Management URL",
			Type:        configuration.FieldTypeString,
			Required:    true,
			Description: "Address of the CLIProxyAPI proxy",
			Placeholder: "https://proxy.example.com",
		},
		{
			Name:        "managementKey",
			Label:       "Management key",
			Type:        configuration.FieldTypeString,
			Required:    true,
			Sensitive:   true,
			Description: "Management secret of the proxy",
		},
		{
			Name:        "strategy",
			Label:       "Strategy",
			Type:        configuration.FieldTypeSelect,
			Required:    true,
			Default:     StrategyFillFirst,
			Description: "How the proxy picks an account for each request",
			TypeOptions: &configuration.TypeOptions{
				Select: &configuration.SelectTypeOptions{
					Options: []configuration.FieldOption{
						{Label: "Fill first", Value: StrategyFillFirst},
						{Label: "Spread", Value: StrategySpread},
					},
				},
			},
		},
	}
}

func (c *CLIProxy) Actions() []core.Action { return []core.Action{} }

func (c *CLIProxy) Triggers() []core.Trigger { return []core.Trigger{} }

func (c *CLIProxy) Cleanup(ctx core.IntegrationCleanupContext) error { return nil }

func (c *CLIProxy) HandleRequest(ctx core.HTTPRequestContext) {}

func (c *CLIProxy) Hooks() []core.Hook { return []core.Hook{} }

func (c *CLIProxy) HandleHook(ctx core.IntegrationHookContext) error { return nil }

func (c *CLIProxy) ListResources(resourceType string, ctx core.ListResourcesContext) ([]core.IntegrationResource, error) {
	return []core.IntegrationResource{}, nil
}

// Sync sets the strategy on the proxy's openbot-pool plugin, which also
// checks the address, the management key and that the plugin is loaded.
func (c *CLIProxy) Sync(ctx core.SyncContext) error {
	rawURL, err := configValue(ctx.Integration, "managementURL")
	if err != nil {
		return err
	}
	managementURL, err := normalizeURL(rawURL)
	if err != nil {
		return err
	}
	key, err := configValue(ctx.Integration, "managementKey")
	if err != nil {
		return err
	}
	if key == "" {
		return errors.New("managementKey is required")
	}
	// A missing strategy means the default.
	strategy, _ := configValue(ctx.Integration, "strategy")
	if strategy == "" {
		strategy = StrategyFillFirst
	}
	if strategy != StrategyFillFirst && strategy != StrategySpread {
		return fmt.Errorf("strategy must be %s or %s", StrategyFillFirst, StrategySpread)
	}

	if err := setStrategy(ctx.HTTP, managementURL, key, strategy); err != nil {
		return err
	}
	ctx.Integration.Ready()
	return nil
}

// configValue reads a configuration value, decrypting sensitive ones.
func configValue(integration core.IntegrationContext, name string) (string, error) {
	value, err := integration.GetConfig(name)
	if err != nil {
		return "", fmt.Errorf("failed to read %s: %w", name, err)
	}
	return strings.TrimSpace(string(value)), nil
}

func normalizeURL(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	parsed, err := url.Parse(trimmed)
	if trimmed == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("managementURL must be an http or https address without a query or #")
	}
	return trimmed, nil
}

func setStrategy(httpCtx core.HTTPContext, managementURL, key, strategy string) error {
	body, err := json.Marshal(map[string]string{"strategy": strategy})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, managementURL+strategyPath, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("failed to build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")

	res, err := httpCtx.Do(req)
	if err != nil {
		message := fmt.Sprintf("request failed: %v", err)
		return core.NewProviderTransportError(message, errors.New(message))
	}
	defer res.Body.Close()
	responseBody, _ := io.ReadAll(io.LimitReader(res.Body, 4096))

	switch {
	case res.StatusCode >= http.StatusOK && res.StatusCode < http.StatusMultipleChoices:
		return nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("the proxy rejected the management key (%d)", res.StatusCode)
	case res.StatusCode == http.StatusNotFound:
		return errors.New("the proxy answered 404: check the URL, that remote management is on and that the openbot-pool plugin is loaded")
	default:
		message := fmt.Sprintf("request got %d code: %s", res.StatusCode, string(responseBody))
		return core.NewProviderAPIError(res.StatusCode, message, errors.New(message))
	}
}
