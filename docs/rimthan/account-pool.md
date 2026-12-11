# Account pool proxy

Agent stages in this workspace reach models through a CLIProxyAPI proxy.
The proxy pools several Codex and Claude subscription accounts.

The SuperPlane `cliproxy` integration sets the pool strategy.

- `fillFirst` uses one account until it gets close to a limit.
- `spread` shares sessions across accounts.

The OpenAI integration's Base URL points to the proxy's `/v1` address.
