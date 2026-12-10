package cliproxy

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/superplanehq/superplane/pkg/core"
	"github.com/superplanehq/superplane/test/support/contexts"
)

func sync(t *testing.T, config map[string]any, responses ...*http.Response) (*contexts.IntegrationContext, *contexts.HTTPContext, error) {
	t.Helper()
	httpCtx := &contexts.HTTPContext{Responses: responses}
	integrationCtx := &contexts.IntegrationContext{Configuration: config}
	err := (&CLIProxy{}).Sync(core.SyncContext{
		Logger:        logrus.NewEntry(logrus.New()),
		Configuration: config,
		HTTP:          httpCtx,
		Integration:   integrationCtx,
	})
	return integrationCtx, httpCtx, err
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestSync_SetsTheStrategyOnThePlugin(t *testing.T) {
	integrationCtx, httpCtx, err := sync(t, map[string]any{
		"managementURL": "https://proxy.example.com/",
		"managementKey": "mgmt-key",
		"strategy":      StrategySpread,
	}, response(http.StatusOK, `{"strategy":"spread"}`))

	require.NoError(t, err)
	assert.Equal(t, "ready", integrationCtx.State)
	require.Len(t, httpCtx.Requests, 1)
	req := httpCtx.Requests[0]
	assert.Equal(t, http.MethodPut, req.Method)
	assert.Equal(t, "https://proxy.example.com/v0/management/openbot-pool/strategy", req.URL.String())
	assert.Equal(t, "Bearer mgmt-key", req.Header.Get("Authorization"))
	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"strategy":"spread"}`, string(body))
}

func TestSync_DefaultsToFillFirst(t *testing.T) {
	_, httpCtx, err := sync(t, map[string]any{
		"managementURL": "https://proxy.example.com",
		"managementKey": "mgmt-key",
	}, response(http.StatusOK, `{"strategy":"fillFirst"}`))

	require.NoError(t, err)
	body, err := io.ReadAll(httpCtx.Requests[0].Body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"strategy":"fillFirst"}`, string(body))
}

func TestSync_ExplainsProxyErrors(t *testing.T) {
	config := map[string]any{"managementURL": "https://proxy.example.com", "managementKey": "mgmt-key", "strategy": StrategyFillFirst}
	tests := []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "management key"},
		{http.StatusNotFound, "check the URL"},
		{http.StatusInternalServerError, "500"},
	}
	for _, tt := range tests {
		integrationCtx, _, err := sync(t, config, response(tt.status, `{"error":"x"}`))
		require.Error(t, err)
		assert.Contains(t, err.Error(), tt.want)
		assert.NotEqual(t, "ready", integrationCtx.State)
	}
}

func TestSync_RejectsBadConfiguration(t *testing.T) {
	tests := map[string]map[string]any{
		"missing URL":      {"managementKey": "k"},
		"URL without http": {"managementURL": "proxy.example.com", "managementKey": "k"},
		"URL with query":   {"managementURL": "https://proxy.example.com?x=1", "managementKey": "k"},
		"URL with hash":    {"managementURL": "https://proxy.example.com#x", "managementKey": "k"},
		"missing key":      {"managementURL": "https://proxy.example.com"},
		"unknown strategy": {"managementURL": "https://proxy.example.com", "managementKey": "k", "strategy": "roundRobin"},
	}
	for name, config := range tests {
		_, httpCtx, err := sync(t, config)
		assert.Error(t, err, name)
		assert.Empty(t, httpCtx.Requests, name)
	}
}

func TestSync_ReportsUnreadableKey(t *testing.T) {
	config := map[string]any{"managementURL": "https://proxy.example.com", "managementKey": 42}
	_, httpCtx, err := sync(t, config)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a string")
	assert.Empty(t, httpCtx.Requests)
}

func TestConfiguration(t *testing.T) {
	fields := (&CLIProxy{}).Configuration()
	require.Len(t, fields, 3)
	assert.Equal(t, "managementURL", fields[0].Name)
	assert.True(t, fields[0].Required)
	assert.Equal(t, "managementKey", fields[1].Name)
	assert.True(t, fields[1].Sensitive)
	assert.Equal(t, "strategy", fields[2].Name)
	assert.Equal(t, StrategyFillFirst, fields[2].Default)
	require.NotNil(t, fields[2].TypeOptions.Select)
	assert.Len(t, fields[2].TypeOptions.Select.Options, 2)
}
