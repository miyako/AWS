# Cognito

`cs.AWSKit.Cognito.new(target; {profile; region})`

User pools: `signIn(app)` (PKCE, loopback; the app client needs the callback `http://localhost:8765/callback`; tokens arrive as `id_token`, `access_token`, `refresh_token`), `refresh(domain; clientId; token)`, `userPools()`, `createAppClient(...)`, `createIdentityProvider(...)`. The ID token signature is not verified; a server accepting tokens from clients must verify it against the pool JWKS.

Every method returns `{ok; value}` or `{ok: False; error: {code; message}}`.
