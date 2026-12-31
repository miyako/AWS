// Cognito user pools: end-user sign-in (authorization code + PKCE) and SSO federation setup.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

var (
	domainPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	cognitoScheme = "https://" // replaced only by tests
	openBrowser   = func(target string) error {
		switch runtime.GOOS {
		case "darwin":
			return exec.Command("/usr/bin/open", target).Run()
		case "windows":
			return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Run()
		default:
			return exec.Command("xdg-open", target).Run()
		}
	}
)

type signInParams struct {
	Common
	Domain           string   `json:"domain"` // host name only, e.g. x.auth.<region>.amazoncognito.com
	ClientID         string   `json:"clientId"`
	Port             int      `json:"port,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	IdentityProvider string   `json:"identityProvider,omitempty"`
}

type refreshParams struct {
	Common
	Domain       string `json:"domain"`
	ClientID     string `json:"clientId"`
	RefreshToken string `json:"refreshToken"`
}

func random() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func tokens(ctx context.Context, domain string, form url.Values) (any, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, cognitoScheme+domain+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var body map[string]any
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token endpoint returned %d: %v", response.StatusCode, body["error"])
	}
	return body, nil
}

// signIn opens the system browser and waits on a loopback redirect. The tokens come
// straight from the token endpoint over TLS and are never written to disk.
func signIn(ctx context.Context, p signInParams) (any, error) {
	if err := need("domain", p.Domain, "clientId", p.ClientID); err != nil {
		return nil, err
	}
	if cognitoScheme == "https://" && !domainPattern.MatchString(p.Domain) {
		return nil, usageError("domain must be a host name")
	}
	if p.Port == 0 {
		p.Port = 8765
	}
	if len(p.Scopes) == 0 {
		p.Scopes = []string{"openid", "email", "profile"}
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p.Port))
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	redirect := fmt.Sprintf("http://localhost:%d/callback", listener.Addr().(*net.TCPAddr).Port)
	state, verifier := random(), random()
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{"response_type": {"code"}, "client_id": {p.ClientID}, "redirect_uri": {redirect},
		"scope": {strings.Join(p.Scopes, " ")}, "state": {state}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}}
	if p.IdentityProvider != "" {
		query.Set("identity_provider", p.IdentityProvider)
	}
	type answer struct{ code, failure string }
	answers := make(chan answer, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/callback" || q.Get("state") != state {
			http.Error(w, "not found", http.StatusNotFound) // ignore stray or forged requests
			return
		}
		_, _ = io.WriteString(w, "Sign-in finished. You can close this window.")
		select {
		case answers <- answer{q.Get("code"), q.Get("error")}:
		default:
		}
	})}
	go func() { _ = server.Serve(listener) }()
	defer func() {
		grace, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(grace)
	}()
	if err := openBrowser(cognitoScheme + p.Domain + "/oauth2/authorize?" + query.Encode()); err != nil {
		return nil, fmt.Errorf("cannot open a browser: %w", err)
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case got := <-answers:
		if got.failure != "" || got.code == "" {
			return nil, errors.New("sign-in refused: " + got.failure)
		}
		return tokens(ctx, p.Domain, url.Values{"grant_type": {"authorization_code"}, "client_id": {p.ClientID},
			"code": {got.code}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	}
}

func cognito(ctx context.Context, c Common) (*cip.Client, error) {
	cfg, err := load(ctx, c, "")
	if err != nil {
		return nil, err
	}
	return cip.NewFromConfig(cfg), nil
}

type appClientParams struct {
	Common
	UserPoolID        string   `json:"userPoolId"`
	Name              string   `json:"name"`
	CallbackURLs      []string `json:"callbackUrls"`
	IdentityProviders []string `json:"identityProviders,omitempty"`
}

type providerParams struct {
	Common
	UserPoolID       string            `json:"userPoolId"`
	Name             string            `json:"name"`
	Type             string            `json:"type"` // SAML or OIDC
	Details          map[string]string `json:"details"`
	AttributeMapping map[string]string `json:"attributeMapping,omitempty"`
}

func init() {
	operations["cognito sign-in"] = op(signIn)
	operations["cognito refresh"] = op(func(ctx context.Context, p refreshParams) (any, error) {
		if err := need("domain", p.Domain, "clientId", p.ClientID, "refreshToken", p.RefreshToken); err != nil {
			return nil, err
		}
		if cognitoScheme == "https://" && !domainPattern.MatchString(p.Domain) {
			return nil, usageError("domain must be a host name")
		}
		return tokens(ctx, p.Domain, url.Values{"grant_type": {"refresh_token"}, "client_id": {p.ClientID}, "refresh_token": {p.RefreshToken}})
	})
	operations["cognito list-user-pools"] = op(func(ctx context.Context, p Common) (any, error) {
		client, err := cognito(ctx, p)
		if err != nil {
			return nil, err
		}
		pools := []map[string]string{}
		pages := cip.NewListUserPoolsPaginator(client, &cip.ListUserPoolsInput{MaxResults: aws.Int32(60)})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, pool := range page.UserPools {
				pools = append(pools, map[string]string{"id": aws.ToString(pool.Id), "name": aws.ToString(pool.Name)})
			}
		}
		return pools, nil
	})
	operations["cognito create-app-client"] = op(func(ctx context.Context, p appClientParams) (any, error) {
		if err := need("userPoolId", p.UserPoolID, "name", p.Name); err != nil {
			return nil, err
		}
		if len(p.CallbackURLs) == 0 {
			return nil, usageError("callbackUrls is required")
		}
		client, err := cognito(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		if len(p.IdentityProviders) == 0 {
			p.IdentityProviders = []string{"COGNITO"}
		}
		out, err := client.CreateUserPoolClient(ctx, &cip.CreateUserPoolClientInput{
			UserPoolId: &p.UserPoolID, ClientName: &p.Name, GenerateSecret: false,
			CallbackURLs: p.CallbackURLs, SupportedIdentityProviders: p.IdentityProviders,
			AllowedOAuthFlowsUserPoolClient: true,
			AllowedOAuthFlows:               []types.OAuthFlowType{types.OAuthFlowTypeCode},
			AllowedOAuthScopes:              []string{"openid", "email", "profile"}})
		if err != nil {
			return nil, err
		}
		return map[string]string{"clientId": aws.ToString(out.UserPoolClient.ClientId)}, nil
	})
	operations["cognito create-identity-provider"] = op(func(ctx context.Context, p providerParams) (any, error) {
		if err := need("userPoolId", p.UserPoolID, "name", p.Name); err != nil {
			return nil, err
		}
		if p.Type != "SAML" && p.Type != "OIDC" {
			return nil, usageError("type must be SAML or OIDC")
		}
		client, err := cognito(ctx, p.Common)
		if err != nil {
			return nil, err
		}
		_, err = client.CreateIdentityProvider(ctx, &cip.CreateIdentityProviderInput{
			UserPoolId: &p.UserPoolID, ProviderName: &p.Name, ProviderType: types.IdentityProviderTypeType(p.Type),
			ProviderDetails: p.Details, AttributeMapping: p.AttributeMapping})
		if err != nil {
			return nil, err
		}
		return map[string]string{"name": p.Name}, nil
	})
}
