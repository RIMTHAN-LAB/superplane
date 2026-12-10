package openai

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/superplanehq/superplane/pkg/core"
	contexts "github.com/superplanehq/superplane/test/support/contexts"
)

func TestResolveSecrets(t *testing.T) {
	t.Parallel()

	secrets, err := (&OpenAI{}).ResolveSecrets(core.IntegrationSecretContext{
		Integration: &contexts.IntegrationContext{
			Configuration: map[string]any{
				"apiKey": "sk-test",
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []byte("sk-test"), secrets.Values[integrationSecretOpenAIAPIKey])
	assert.Contains(t, secrets.Usage, "OPENAI_API_KEY")
	assert.NotContains(t, secrets.Usage, "sk-test")
	assert.Empty(t, secrets.Setup)
}

func TestResolveSecretsWithBaseURL(t *testing.T) {
	t.Parallel()

	secrets, err := (&OpenAI{}).ResolveSecrets(core.IntegrationSecretContext{
		Integration: &contexts.IntegrationContext{
			Configuration: map[string]any{
				"apiKey":  "sk-test",
				"baseURL": " https://proxy.example.com/v1/ ",
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []byte("https://proxy.example.com/v1"), secrets.Values[integrationSecretOpenAIBaseURL])
	assert.Contains(t, secrets.Usage, "OPENAI_BASE_URL")
}

func TestResolveSecretsWithoutBaseURL(t *testing.T) {
	t.Parallel()

	secrets, err := (&OpenAI{}).ResolveSecrets(core.IntegrationSecretContext{
		Integration: &contexts.IntegrationContext{
			Configuration: map[string]any{"apiKey": "sk-test", "baseURL": ""},
		},
	})
	require.NoError(t, err)
	assert.NotContains(t, secrets.Values, integrationSecretOpenAIBaseURL)
	assert.NotContains(t, secrets.Usage, "OPENAI_BASE_URL")
}
