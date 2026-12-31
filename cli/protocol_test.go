// Offline tests: a fake AWS endpoint stands in for the services.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials/ssocreds"
)

func call(op, input string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(strings.Fields(op), strings.NewReader(input), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// sandbox isolates HOME, shared config and credentials from the machine running the tests.
func sandbox(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	home := t.TempDir()
	config := filepath.Join(home, "config")
	_ = os.WriteFile(config, []byte("[profile dev]\nsso_session = corp\nsso_account_id = 1\nsso_role_name = r\nregion = us-east-1\n[sso-session corp]\nsso_start_url = https://example.awsapps.com/start\nsso_region = us-east-1\n"), 0o600)
	for key, value := range map[string]string{"HOME": home, "USERPROFILE": home, "AWS_CONFIG_FILE": config,
		"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(home, "none"), "AWS_PROFILE": "", "AWS_REGION": "us-east-1",
		"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_SESSION_TOKEN": "",
		"AWS_ENDPOINT_URL": server.URL, "AWS_EC2_METADATA_DISABLED": "true"} {
		t.Setenv(key, value)
	}
	return home
}

func TestRejectsBadInput(t *testing.T) {
	for op, input := range map[string]string{
		"nope": "", "s3 nope": "{}", "s3 list": `{"bucket":"b","typo":1}`, "s3 upload": `{"bucket":"b","source":"relative","region":"us-east-1"}`,
		"iam create-role": `{"name":"x","trustPolicy":"text"}`, "sso login-poll": `{"handle":"../../etc"}`,
		"cdn create": `{"bucket":"b","aliases":["a.example"]}`, "sts whoami": `{} {}`,
	} {
		code, stdout, stderr := call(op, input)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "invalid_arguments") || strings.Count(stderr, "\n") != 1 {
			t.Errorf("%s: %d %q %q", op, code, stdout, stderr)
		}
	}
}

func TestSignedCallAndAPIError(t *testing.T) {
	sandbox(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
			t.Error("request is not SigV4 signed")
		}
		w.Header().Set("Content-Type", "text/xml")
		if strings.HasPrefix(r.URL.Path, "/denied") {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>no</Message></Error>`)
			return
		}
		_, _ = io.WriteString(w, `<ListBucketResult><Contents><Key>a.txt</Key><Size>3</Size><LastModified>2026-01-02T03:04:05Z</LastModified></Contents></ListBucketResult>`)
	})
	code, stdout, stderr := call("s3 list", `{"bucket":"ok"}`)
	if code != 0 || !strings.Contains(stdout, `"key":"a.txt"`) {
		t.Fatal(code, stdout, stderr)
	}
	code, _, stderr = call("s3 list", `{"bucket":"denied"}`)
	if code != 1 || !strings.Contains(stderr, `"code":"AccessDenied"`) {
		t.Fatal(code, stderr)
	}
}

func TestUploadFolderSkipsHiddenFiles(t *testing.T) {
	seen := map[string]string{}
	sandbox(t, func(w http.ResponseWriter, r *http.Request) { seen[r.URL.Path] = r.Header.Get("Content-Type") })
	site := t.TempDir()
	for _, name := range []string{"index.html", ".env", ".well-known/x.txt", "css/a.css"} {
		file := filepath.Join(site, name)
		_ = os.MkdirAll(filepath.Dir(file), 0o700)
		_ = os.WriteFile(file, []byte("x"), 0o600)
	}
	source, _ := json.Marshal(site)
	code, stdout, stderr := call("s3 upload", `{"bucket":"b","source":`+string(source)+`}`)
	if code != 0 || len(seen) != 3 || !strings.HasPrefix(seen["/b/index.html"], "text/html") {
		t.Fatal(code, stdout, stderr, seen)
	}
}

func TestDeviceLoginWritesSDKTokenCache(t *testing.T) {
	sandbox(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/client/register":
			_, _ = io.WriteString(w, `{"clientId":"c","clientSecret":"s","clientSecretExpiresAt":4102444800}`)
		case "/device_authorization":
			_, _ = io.WriteString(w, `{"deviceCode":"d","userCode":"U-1","verificationUri":"https://v","expiresIn":600}`)
		case "/token":
			_, _ = io.WriteString(w, `{"accessToken":"at","refreshToken":"rt","expiresIn":3600}`)
		}
	})
	code, stdout, stderr := call("sso login-start", `{"profile":"dev"}`)
	var started struct{ Result struct{ Handle string } }
	if code != 0 || json.Unmarshal([]byte(stdout), &started) != nil || strings.Contains(stdout, `"d"`) {
		t.Fatal(code, stdout, stderr)
	}
	code, stdout, stderr = call("sso login-poll", `{"handle":"`+started.Result.Handle+`"}`)
	if code != 0 || !strings.Contains(stdout, `"authorized"`) || strings.Contains(stdout, `"at"`) {
		t.Fatal(code, stdout, stderr)
	}
	path, _ := ssocreds.StandardCachedTokenFilepath("corp")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `"accessToken":"at"`) {
		t.Fatal(err, string(data))
	}
}

func TestPKCESignIn(t *testing.T) {
	var challenge string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("code") != "abc" || r.FormValue("code_verifier") == "" || challenge == "" {
			w.WriteHeader(400)
		}
		_, _ = io.WriteString(w, `{"id_token":"i"}`)
	}))
	defer issuer.Close()
	oldScheme, oldOpen := cognitoScheme, openBrowser
	defer func() { cognitoScheme, openBrowser = oldScheme, oldOpen }()
	cognitoScheme = "http://"
	openBrowser = func(target string) error {
		u, _ := url.Parse(target)
		challenge = u.Query().Get("code_challenge")
		go func() {
			response, err := http.Get(u.Query().Get("redirect_uri") + "?code=abc&state=" + u.Query().Get("state"))
			if err == nil {
				response.Body.Close()
			}
		}()
		return nil
	}
	host := strings.TrimPrefix(issuer.URL, "http://")
	code, stdout, stderr := call("cognito sign-in", `{"domain":"`+host+`","clientId":"c","port":18765}`)
	if code != 0 || !strings.Contains(stdout, `"id_token":"i"`) {
		t.Fatal(code, stdout, stderr)
	}
}

func TestBucketPolicyMergeKeepsOtherStatements(t *testing.T) {
	once, err := mergePolicy(`{"Version":"2012-10-17","Statement":[{"Sid":"Mine","Effect":"Deny"}]}`, "b", "arn:x")
	if err != nil {
		t.Fatal(err)
	}
	twice, err := mergePolicy(once, "b", "arn:x")
	if err != nil || once != twice || !strings.Contains(twice, `"Sid":"Mine"`) {
		t.Fatal(err, once, twice)
	}
}

func TestCreateDistributionAndBucketPolicy(t *testing.T) {
	var sent, policy string
	sandbox(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.HasSuffix(r.URL.Path, "/origin-access-control"):
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `<OriginAccessControl><Id>OAC1</Id></OriginAccessControl>`)
		case strings.HasSuffix(r.URL.Path, "/distribution"):
			sent = string(body)
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `<Distribution><Id>E1</Id><ARN>arn:aws:cloudfront::1:distribution/E1</ARN><DomainName>d.cloudfront.net</DomainName><Status>InProgress</Status></Distribution>`)
		case r.URL.Query().Has("policy") && r.Method == http.MethodGet:
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchBucketPolicy</Code></Error>`)
		case r.URL.Query().Has("policy"):
			policy = string(body)
		}
	})
	code, stdout, stderr := call("cdn create", `{"bucket":"b","aliases":["a.example"],"certificateArn":"arn:aws:acm:us-east-1:1:certificate/c"}`)
	if code != 0 || !strings.Contains(stdout, `"id":"E1"`) {
		t.Fatal(code, stdout, stderr)
	}
	if !strings.Contains(sent, "<OriginAccessControlId>OAC1</OriginAccessControlId>") || !strings.Contains(sent, "TLSv1.2_2021") {
		t.Fatal(sent)
	}
	if !strings.Contains(policy, "distribution/E1") {
		t.Fatal(policy)
	}
}
