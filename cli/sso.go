// IAM Identity Center (the former "AWS SSO") device authorization flow.
// The token cache is written where the SDK and AWS CLI v2 already look for it.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
	"github.com/aws/aws-sdk-go-v2/service/sso"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc"
	"github.com/aws/aws-sdk-go-v2/service/ssooidc/types"
)

type pendingLogin struct {
	Session, StartURL, Region, ClientID, ClientSecret, DeviceCode string
	Expires, RegistrationExpires                                  time.Time
}

type handleParams struct {
	Common
	Handle string `json:"handle"`
}

var handlePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func ssoSession(ctx context.Context, profile string) (*config.SSOSession, error) {
	if profile == "" {
		profile = "default"
	}
	shared, err := config.LoadSharedConfigProfile(ctx, profile, func(o *config.LoadSharedConfigOptions) {
		if file := os.Getenv("AWS_CONFIG_FILE"); file != "" {
			o.ConfigFiles = []string{file}
		}
	})
	if err != nil {
		return nil, err
	}
	if shared.SSOSession == nil {
		return nil, usageError("profile " + profile + " has no sso_session")
	}
	return shared.SSOSession, nil
}

// writePrivate replaces path atomically; CreateTemp makes the file owner-only (0600).
func writePrivate(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".awskit-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func pendingPath(handle string) (string, error) {
	if !handlePattern.MatchString(handle) {
		return "", usageError("invalid handle")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".aws", "sso", "cache", "awskit-pending-"+handle+".json"), nil
}

func oidc(ctx context.Context, region string) (*ssooidc.Client, error) {
	cfg, err := load(ctx, Common{Region: region}, "")
	if err != nil {
		return nil, err
	}
	return ssooidc.NewFromConfig(cfg), nil
}

func loginStart(ctx context.Context, p Common) (any, error) {
	session, err := ssoSession(ctx, p.Profile)
	if err != nil {
		return nil, err
	}
	client, err := oidc(ctx, session.SSORegion)
	if err != nil {
		return nil, err
	}
	registration, err := client.RegisterClient(ctx, &ssooidc.RegisterClientInput{
		ClientName: aws.String("awskit"), ClientType: aws.String("public"), Scopes: []string{"sso:account:access"}})
	if err != nil {
		return nil, err
	}
	device, err := client.StartDeviceAuthorization(ctx, &ssooidc.StartDeviceAuthorizationInput{
		ClientId: registration.ClientId, ClientSecret: registration.ClientSecret, StartUrl: aws.String(session.SSOStartURL)})
	if err != nil {
		return nil, err
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	handle := hex.EncodeToString(random)
	path, err := pendingPath(handle)
	if err != nil {
		return nil, err
	}
	err = writePrivate(path, pendingLogin{
		Session: session.Name, StartURL: session.SSOStartURL, Region: session.SSORegion,
		ClientID: aws.ToString(registration.ClientId), ClientSecret: aws.ToString(registration.ClientSecret),
		DeviceCode:          aws.ToString(device.DeviceCode),
		Expires:             time.Now().Add(time.Duration(device.ExpiresIn) * time.Second),
		RegistrationExpires: time.Unix(registration.ClientSecretExpiresAt, 0),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"handle": handle, "userCode": aws.ToString(device.UserCode),
		"verificationUri":         aws.ToString(device.VerificationUri),
		"verificationUriComplete": aws.ToString(device.VerificationUriComplete),
		"interval":                max(device.Interval, 5), "expiresIn": device.ExpiresIn}, nil
}

func loginPoll(ctx context.Context, p handleParams) (any, error) {
	path, err := pendingPath(p.Handle)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, usageError("unknown or finished login handle")
	}
	var state pendingLogin
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	if time.Now().After(state.Expires) {
		_ = os.Remove(path)
		return nil, usageError("login expired; start again")
	}
	client, err := oidc(ctx, state.Region)
	if err != nil {
		return nil, err
	}
	token, err := client.CreateToken(ctx, &ssooidc.CreateTokenInput{
		ClientId: &state.ClientID, ClientSecret: &state.ClientSecret, DeviceCode: &state.DeviceCode,
		GrantType: aws.String("urn:ietf:params:oauth:grant-type:device_code")})
	var pending *types.AuthorizationPendingException
	var slow *types.SlowDownException
	switch {
	case errors.As(err, &pending):
		return map[string]string{"status": "pending"}, nil
	case errors.As(err, &slow):
		return map[string]string{"status": "slow_down"}, nil
	case err != nil:
		return nil, err
	}
	cache, err := ssocreds.StandardCachedTokenFilepath(state.Session)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(time.Duration(token.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	err = writePrivate(cache, map[string]string{
		"startUrl": state.StartURL, "region": state.Region,
		"accessToken": aws.ToString(token.AccessToken), "expiresAt": expires,
		"refreshToken": aws.ToString(token.RefreshToken),
		"clientId":     state.ClientID, "clientSecret": state.ClientSecret,
		"registrationExpiresAt": state.RegistrationExpires.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, err
	}
	_ = os.Remove(path)
	return map[string]string{"status": "authorized", "expiresAt": expires}, nil
}

func logout(ctx context.Context, p Common) (any, error) {
	session, err := ssoSession(ctx, p.Profile)
	if err != nil {
		return nil, err
	}
	cache, err := ssocreds.StandardCachedTokenFilepath(session.Name)
	if err != nil {
		return nil, err
	}
	revoked := false
	var cached struct {
		AccessToken string `json:"accessToken"`
	}
	if data, err := os.ReadFile(cache); err == nil && json.Unmarshal(data, &cached) == nil && cached.AccessToken != "" {
		if cfg, err := load(ctx, Common{Region: session.SSORegion}, ""); err == nil {
			_, err = sso.NewFromConfig(cfg).Logout(ctx, &sso.LogoutInput{AccessToken: &cached.AccessToken})
			revoked = err == nil
		}
	}
	if err := os.Remove(cache); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return map[string]bool{"cacheRemoved": true, "revoked": revoked}, nil
}

func init() {
	operations["sso login-start"] = op(loginStart)
	operations["sso login-poll"] = op(loginPoll)
	operations["sso logout"] = op(logout)
}
